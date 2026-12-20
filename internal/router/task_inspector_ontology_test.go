package router

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/alicebob/miniredis/v2"
	"github.com/hibiken/asynq"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func enqueueOntologyTestTask(
	t *testing.T,
	client *asynq.Client,
	queue string,
	taskType string,
	payload string,
	taskID string,
	opts ...asynq.Option,
) {
	t.Helper()
	allOpts := append([]asynq.Option{asynq.Queue(queue), asynq.TaskID(taskID)}, opts...)
	_, err := client.Enqueue(asynq.NewTask(taskType, []byte(payload)), allOpts...)
	require.NoError(t, err)
}

func newOntologyTestInspector(t *testing.T) (*miniredis.Miniredis, *redis.Client, *asynq.Client, *asynqTaskInspector) {
	t.Helper()
	server := miniredis.RunT(t)
	redisClient := redis.NewClient(&redis.Options{Addr: server.Addr()})
	asynqClient := asynq.NewClientFromRedisClient(redisClient)
	t.Cleanup(func() {
		_ = asynqClient.Close()
		_ = redisClient.Close()
	})
	inspector := &asynqTaskInspector{
		inspector: asynq.NewInspectorFromRedisClient(redisClient),
		redis:     redisClient,
	}
	return server, redisClient, asynqClient, inspector
}

func TestHasLiveOntologyCompileTask(t *testing.T) {
	t.Run("empty queue returns false for direct lookup and atomic snapshot", func(t *testing.T) {
		_, _, _, inspector := newOntologyTestInspector(t)

		liveDirect, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-missing", "ont-run:run-missing")
		require.NoError(t, err)
		require.False(t, liveDirect)

		liveSnapshot, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-missing", "")
		require.NoError(t, err)
		require.False(t, liveSnapshot)
	})

	t.Run("direct task_id lookup checks exact live state, run_id, queue and type", func(t *testing.T) {
		_, _, asynqClient, inspector := newOntologyTestInspector(t)

		enqueueOntologyTestTask(
			t, asynqClient, types.QueueOntology, types.TypeOntologyCompile,
			`{"tenant_id":1,"database_id":"db-1","run_id":"run-pending"}`,
			"ont-run:run-pending",
		)
		enqueueOntologyTestTask(
			t, asynqClient, types.QueueOntology, types.TypeOntologyCompile,
			`{"tenant_id":1,"database_id":"db-1","run_id":"run-scheduled"}`,
			"ont-sync:db-1:202612201500",
			asynq.ProcessAt(time.Now().Add(time.Hour)),
		)
		enqueueOntologyTestTask(
			t, asynqClient, types.QueueDefault, types.TypeOntologyCompile,
			`{"tenant_id":1,"database_id":"db-1","run_id":"run-wrong-queue"}`,
			"ont-run:run-wrong-queue",
		)
		enqueueOntologyTestTask(
			t, asynqClient, types.QueueOntology, types.TypeDocumentProcess,
			`{"tenant_id":1,"database_id":"db-1","run_id":"run-wrong-type"}`,
			"ont-run:run-wrong-type",
		)
		enqueueOntologyTestTask(
			t, asynqClient, types.QueueOntology, types.TypeOntologyCompile,
			`{"tenant_id":1,"database_id":"db-1","run_id":"run-archived"}`,
			"ont-run:run-archived",
		)
		require.NoError(t, inspector.inspector.ArchiveTask(types.QueueOntology, "ont-run:run-archived"))

		livePending, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-pending", "ont-run:run-pending")
		require.NoError(t, err)
		require.True(t, livePending)

		liveScheduled, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-scheduled", "ont-sync:db-1:202612201500")
		require.NoError(t, err)
		require.True(t, liveScheduled)

		// 同一 taskID 但 payload run_id 不匹配（模拟 ErrTaskIDConflict 后留下的孤儿 run）。
		liveMismatch, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-orphan", "ont-sync:db-1:202612201500")
		require.NoError(t, err)
		require.False(t, liveMismatch)

		liveWrongQueue, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-wrong-queue", "ont-run:run-wrong-queue")
		require.NoError(t, err)
		require.False(t, liveWrongQueue)

		liveWrongType, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-wrong-type", "ont-run:run-wrong-type")
		require.NoError(t, err)
		require.False(t, liveWrongType)

		liveArchived, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-archived", "ont-run:run-archived")
		require.NoError(t, err)
		require.False(t, liveArchived)

		require.NoError(t, inspector.inspector.DeleteTask(types.QueueOntology, "ont-run:run-pending"))
		liveDeleted, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-pending", "ont-run:run-pending")
		require.NoError(t, err)
		require.False(t, liveDeleted)
	})

	t.Run("atomic snapshot finds target across many tasks and ignores other queues or types", func(t *testing.T) {
		_, _, asynqClient, inspector := newOntologyTestInspector(t)

		const total = listPageSize + 20
		for i := 0; i < total; i++ {
			enqueueOntologyTestTask(
				t, asynqClient, types.QueueOntology, types.TypeOntologyCompile,
				fmt.Sprintf(`{"tenant_id":1,"database_id":"db-1","run_id":"run-%d"}`, i),
				fmt.Sprintf("ont-task-%03d", i),
			)
		}
		enqueueOntologyTestTask(
			t, asynqClient, types.QueueOntology, types.TypeOntologyCompile,
			`{"tenant_id":1,"database_id":"db-1","run_id":"run-scheduled"}`,
			"scheduled-task",
			asynq.ProcessAt(time.Now().Add(time.Hour)),
		)
		enqueueOntologyTestTask(
			t, asynqClient, types.QueueDefault, types.TypeOntologyCompile,
			`{"tenant_id":1,"database_id":"db-1","run_id":"run-wrong-queue"}`,
			"wrong-queue-task",
		)
		enqueueOntologyTestTask(
			t, asynqClient, types.QueueOntology, types.TypeDocumentProcess,
			`{"tenant_id":1,"database_id":"db-1","run_id":"run-wrong-type"}`,
			"wrong-type-task",
		)

		liveFirst, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-0", "")
		require.NoError(t, err)
		require.True(t, liveFirst)

		liveLast, err := inspector.HasLiveOntologyCompileTask(context.Background(), fmt.Sprintf("run-%d", total-1), "")
		require.NoError(t, err)
		require.True(t, liveLast)

		liveScheduled, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-scheduled", "")
		require.NoError(t, err)
		require.True(t, liveScheduled)

		liveWrongQueue, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-wrong-queue", "")
		require.NoError(t, err)
		require.False(t, liveWrongQueue)

		liveWrongType, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-wrong-type", "")
		require.NoError(t, err)
		require.False(t, liveWrongType)
	})

	t.Run("atomic snapshot does not miss target when earlier tasks are consumed mid-scan", func(t *testing.T) {
		_, _, asynqClient, inspector := newOntologyTestInspector(t)

		const total = listPageSize + 20
		// Asynq 使用 LPUSH 入队，最先入队的 run-0 位于列表尾部（原偏移分页的第二页）。
		for i := 0; i < total; i++ {
			enqueueOntologyTestTask(
				t, asynqClient, types.QueueOntology, types.TypeOntologyCompile,
				fmt.Sprintf(`{"tenant_id":1,"database_id":"db-1","run_id":"run-%d"}`, i),
				fmt.Sprintf("ont-shift-%03d", i),
			)
		}

		var shifted atomic.Bool
		inspector.beforeInspectSnapshotTask = func(index int, _ string) {
			if index == 0 && shifted.CompareAndSwap(false, true) {
				// 扫描开始后删除前面 60 条任务，使目标任务在队列中从第二页移至第一页。
				for i := total - 1; i >= total-60; i-- {
					require.NoError(t, inspector.inspector.DeleteTask(types.QueueOntology, fmt.Sprintf("ont-shift-%03d", i)))
				}
			}
		}

		live, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-0", "")
		require.NoError(t, err)
		require.True(t, shifted.Load())
		require.True(t, live, "atomic snapshot must still detect run-0 after queue shifts")
	})

	t.Run("direct lookup and atomic snapshot never miss target under concurrent drains", func(t *testing.T) {
		_, _, asynqClient, inspector := newOntologyTestInspector(t)

		const total = listPageSize + 25
		for i := 0; i < total; i++ {
			enqueueOntologyTestTask(
				t, asynqClient, types.QueueOntology, types.TypeOntologyCompile,
				fmt.Sprintf(`{"tenant_id":1,"database_id":"db-1","run_id":"run-%d"}`, i),
				fmt.Sprintf("ont-drain-%03d", i),
			)
		}

		done := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(done)
			for i := total - 1; i >= 1; i-- {
				_ = inspector.inspector.DeleteTask(types.QueueOntology, fmt.Sprintf("ont-drain-%03d", i))
			}
		}()

		for {
			select {
			case <-done:
				wg.Wait()
				liveDirect, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-0", "ont-drain-000")
				require.NoError(t, err)
				require.True(t, liveDirect)
				liveSnap, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-0", "")
				require.NoError(t, err)
				require.True(t, liveSnap)
				return
			default:
				liveDirect, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-0", "ont-drain-000")
				require.NoError(t, err)
				require.True(t, liveDirect, "direct lookup must never miss live target")
				liveSnap, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-0", "")
				require.NoError(t, err)
				require.True(t, liveSnap, "atomic snapshot must never miss live target")
			}
		}
	})

	t.Run("redis failure and missing redis client return error fail-closed", func(t *testing.T) {
		server, _, _, inspector := newOntologyTestInspector(t)
		server.Close()

		liveDirect, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-1", "ont-run:run-1")
		require.Error(t, err)
		require.False(t, liveDirect)

		liveSnapshot, err := inspector.HasLiveOntologyCompileTask(context.Background(), "run-1", "")
		require.Error(t, err)
		require.False(t, liveSnapshot)

		noRedis := &asynqTaskInspector{inspector: inspector.inspector}
		liveNoRedis, err := noRedis.HasLiveOntologyCompileTask(context.Background(), "run-1", "")
		require.Error(t, err)
		require.False(t, liveNoRedis)
	})

	t.Run("canceled context returns context error", func(t *testing.T) {
		_, _, _, inspector := newOntologyTestInspector(t)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		liveDirect, err := inspector.HasLiveOntologyCompileTask(ctx, "run-1", "ont-run:run-1")
		require.ErrorIs(t, err, context.Canceled)
		require.False(t, liveDirect)

		liveSnapshot, err := inspector.HasLiveOntologyCompileTask(ctx, "run-1", "")
		require.ErrorIs(t, err, context.Canceled)
		require.False(t, liveSnapshot)
	})

	t.Run("noop and nil inspectors are fail-closed", func(t *testing.T) {
		_, noopOK := NewNoopTaskInspector().(interfaces.OntologyCompileTaskInspector)
		require.False(t, noopOK)

		_, nilAsynqOK := NewAsynqTaskInspector(nil, nil).(interfaces.OntologyCompileTaskInspector)
		require.False(t, nilAsynqOK)

		var nilInspector *asynqTaskInspector
		live, err := nilInspector.HasLiveOntologyCompileTask(context.Background(), "run-1", "ont-run:run-1")
		require.Error(t, err)
		require.False(t, live)
	})
}
