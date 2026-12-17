package vector

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Tencent/WeKnora/internal/common"
	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/google/uuid"
	"github.com/pgvector/pgvector-go"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// maxHNSWHalfvecDimension 是 pgvector 对 halfvec HNSW 索引支持的最大维度。
	maxHNSWHalfvecDimension = 4000
	// ontHNSWAdvisoryLockKey 用于在多实例间串行化 ont_embeddings 按维度创建 HNSW 索引。
	ontHNSWAdvisoryLockKey = 0x574B4F4E
	defaultUpsertChunkSize = 200
)

// Record 表示写入 ont_embeddings 的一条语义本体或物理目录向量记录。
type Record struct {
	ID         string
	TenantID   uint64
	DatabaseID string
	ObjectType string
	ObjectID   string
	Content    string
	Embedding  []float32
}

// SearchFilter 描述 ont_embeddings 向量检索的租户、数据库与对象过滤条件。
type SearchFilter struct {
	TenantID         uint64
	DatabaseID       string
	DatabaseIDs      []string
	ObjectType       string
	ObjectTypes      []string
	ExcludeObjectIDs []string
	MinScore         float64
}

// SearchHit 表示向量余弦相似度检索的一条命中记录。
type SearchHit struct {
	ID         string  `json:"id" gorm:"column:id"`
	TenantID   uint64  `json:"tenant_id" gorm:"column:tenant_id"`
	DatabaseID string  `json:"database_id" gorm:"column:database_id"`
	ObjectType string  `json:"object_type" gorm:"column:object_type"`
	ObjectID   string  `json:"object_id" gorm:"column:object_id"`
	Content    string  `json:"content" gorm:"column:content"`
	Dimension  int     `json:"dimension" gorm:"column:dimension"`
	Score      float64 `json:"score" gorm:"column:score"`
}

// Store 定义 ont_embeddings pgvector 存储与检索接口。
type Store interface {
	IsAvailable() bool
	UpsertBatch(ctx context.Context, records []Record) error
	DeleteByDatabase(ctx context.Context, tenantID uint64, databaseID string, objectTypes ...string) error
	DeleteByObjectTypeNotIn(ctx context.Context, tenantID uint64, databaseID, objectType string, keepObjectIDs []string) error
	DeleteByObjectIDs(ctx context.Context, tenantID uint64, databaseID, objectType string, objectIDs []string) error
	Search(ctx context.Context, queryVector []float32, filter SearchFilter, topK int) ([]SearchHit, error)
}

type ontEmbeddingRow struct {
	ID         string              `gorm:"column:id;primaryKey"`
	TenantID   uint64              `gorm:"column:tenant_id;not null"`
	DatabaseID string              `gorm:"column:database_id;not null"`
	ObjectType string              `gorm:"column:object_type;not null"`
	ObjectID   string              `gorm:"column:object_id;not null"`
	Content    string              `gorm:"column:content;not null"`
	Dimension  int                 `gorm:"column:dimension;not null"`
	Embedding  pgvector.HalfVector `gorm:"column:embedding;type:halfvec"`
	UpdatedAt  time.Time           `gorm:"column:updated_at;not null"`
}

func (ontEmbeddingRow) TableName() string {
	return "ont_embeddings"
}

type pgStore struct {
	db             *gorm.DB
	autoIndex      bool
	hnswSeen       sync.Map
	buildHNSWIndex func(dimension int)
}

// NewStore 创建基于 PostgreSQL + pgvector halfvec 的本体向量存储实例。
// 在非 PostgreSQL（例如 SQLite Lite）环境下安全降级，所有方法返回 ErrOntologyUnavailable。
func NewStore(db *gorm.DB) Store {
	return newStoreWithOptions(db, autoHNSWIndexEnabled(), nil)
}

func newStoreWithOptions(db *gorm.DB, autoIndex bool, buildFn func(int)) *pgStore {
	s := &pgStore{
		db:        db,
		autoIndex: autoIndex,
	}
	if buildFn != nil {
		s.buildHNSWIndex = buildFn
	} else {
		s.buildHNSWIndex = s.buildHNSWIndexInBackground
	}
	return s
}

func (s *pgStore) IsAvailable() bool {
	return s != nil && s.db != nil && s.db.Dialector != nil && s.db.Dialector.Name() == "postgres"
}

var ontEmbeddingUpsertConflict = clause.OnConflict{
	Columns: []clause.Column{
		{Name: "database_id"},
		{Name: "object_type"},
		{Name: "object_id"},
	},
	DoUpdates: clause.AssignmentColumns([]string{
		"tenant_id",
		"content",
		"dimension",
		"embedding",
		"updated_at",
	}),
}

func (s *pgStore) UpsertBatch(ctx context.Context, records []Record) error {
	if !s.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if len(records) == 0 {
		return nil
	}

	type dedupKey struct {
		dbID       string
		objectType string
		objectID   string
	}
	now := time.Now().UTC()
	positions := make(map[dedupKey]int, len(records))
	rows := make([]ontEmbeddingRow, 0, len(records))
	dims := make(map[int]struct{})

	for i, rec := range records {
		if rec.TenantID == 0 {
			return fmt.Errorf("ontology embedding record[%d]: tenant_id is required", i)
		}
		dbID := strings.TrimSpace(rec.DatabaseID)
		if dbID == "" {
			return fmt.Errorf("ontology embedding record[%d]: database_id is required", i)
		}
		objType := strings.TrimSpace(rec.ObjectType)
		if !types.IsValidOntologyObjectType(objType) {
			return fmt.Errorf("ontology embedding record[%d]: invalid object_type %q", i, rec.ObjectType)
		}
		objID := strings.TrimSpace(rec.ObjectID)
		if objID == "" {
			return fmt.Errorf("ontology embedding record[%d]: object_id is required", i)
		}
		if len(rec.Embedding) == 0 {
			return fmt.Errorf("ontology embedding record[%d]: embedding vector must not be empty", i)
		}

		id := strings.TrimSpace(rec.ID)
		if id == "" {
			id = uuid.NewString()
		}
		dim := len(rec.Embedding)
		dims[dim] = struct{}{}

		row := ontEmbeddingRow{
			ID:         id,
			TenantID:   rec.TenantID,
			DatabaseID: dbID,
			ObjectType: objType,
			ObjectID:   objID,
			Content:    common.CleanInvalidUTF8(rec.Content),
			Dimension:  dim,
			Embedding:  pgvector.NewHalfVector(rec.Embedding),
			UpdatedAt:  now,
		}
		key := dedupKey{dbID: dbID, objectType: objType, objectID: objID}
		if idx, exists := positions[key]; exists {
			rows[idx] = row
			continue
		}
		positions[key] = len(rows)
		rows = append(rows, row)
	}

	for start := 0; start < len(rows); start += defaultUpsertChunkSize {
		end := start + defaultUpsertChunkSize
		if end > len(rows) {
			end = len(rows)
		}
		if err := s.db.WithContext(ctx).
			Clauses(ontEmbeddingUpsertConflict).
			Create(rows[start:end]).Error; err != nil {
			return fmt.Errorf("upsert ontology embeddings: %w", err)
		}
	}

	for dim := range dims {
		s.ensureHNSWIndex(dim)
	}
	return nil
}

func (s *pgStore) DeleteByDatabase(
	ctx context.Context,
	tenantID uint64,
	databaseID string,
	objectTypes ...string,
) error {
	if !s.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	if tenantID == 0 || dbID == "" {
		return nil
	}
	q := s.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ?", tenantID, dbID)
	cleanedTypes := compactUniqueStrings(objectTypes)
	if len(cleanedTypes) > 0 {
		q = q.Where("object_type IN ?", cleanedTypes)
	}
	if err := q.Delete(&ontEmbeddingRow{}).Error; err != nil {
		return fmt.Errorf("delete ontology embeddings by database: %w", err)
	}
	return nil
}

func (s *pgStore) DeleteByObjectTypeNotIn(
	ctx context.Context,
	tenantID uint64,
	databaseID, objectType string,
	keepObjectIDs []string,
) error {
	if !s.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	dbID := strings.TrimSpace(databaseID)
	objType := strings.TrimSpace(objectType)
	if tenantID == 0 || dbID == "" {
		return nil
	}
	if !types.IsValidOntologyObjectType(objType) {
		return fmt.Errorf("invalid ontology object_type %q", objectType)
	}
	q := s.db.WithContext(ctx).
		Where("tenant_id = ? AND database_id = ? AND object_type = ?", tenantID, dbID, objType)
	cleanedKeep := compactUniqueStrings(keepObjectIDs)
	if len(cleanedKeep) > 0 {
		q = q.Where("object_id NOT IN ?", cleanedKeep)
	}
	if err := q.Delete(&ontEmbeddingRow{}).Error; err != nil {
		return fmt.Errorf("delete stale ontology embeddings: %w", err)
	}
	return nil
}

func (s *pgStore) DeleteByObjectIDs(
	ctx context.Context,
	tenantID uint64,
	databaseID, objectType string,
	objectIDs []string,
) error {
	if !s.IsAvailable() {
		return types.ErrOntologyUnavailable
	}
	if tenantID == 0 {
		return errors.New("delete ontology embeddings: tenant_id is required")
	}
	dbID := strings.TrimSpace(databaseID)
	if dbID == "" {
		return errors.New("delete ontology embeddings: database_id is required")
	}
	objType := strings.TrimSpace(objectType)
	if !types.IsValidOntologyObjectType(objType) {
		return fmt.Errorf("invalid ontology object_type %q", objectType)
	}
	cleanedIDs := compactUniqueStrings(objectIDs)
	if len(cleanedIDs) == 0 {
		return nil
	}
	for start := 0; start < len(cleanedIDs); start += defaultUpsertChunkSize {
		end := start + defaultUpsertChunkSize
		if end > len(cleanedIDs) {
			end = len(cleanedIDs)
		}
		if err := s.db.WithContext(ctx).
			Where("tenant_id = ? AND database_id = ? AND object_type = ? AND object_id IN ?", tenantID, dbID, objType, cleanedIDs[start:end]).
			Delete(&ontEmbeddingRow{}).Error; err != nil {
			return fmt.Errorf("delete ontology embeddings by object ids: %w", err)
		}
	}
	return nil
}

func (s *pgStore) Search(
	ctx context.Context,
	queryVector []float32,
	filter SearchFilter,
	topK int,
) ([]SearchHit, error) {
	if !s.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}
	if filter.TenantID == 0 {
		return nil, errors.New("ontology vector search: tenant_id is required")
	}
	if len(queryVector) == 0 {
		return nil, errors.New("ontology vector search: queryVector must not be empty")
	}
	if topK <= 0 {
		return []SearchHit{}, nil
	}

	dim := len(queryVector)
	s.ensureHNSWIndex(dim)

	dbIDs := mergeUniqueStrings(filter.DatabaseID, filter.DatabaseIDs)
	objTypes := mergeUniqueStrings(filter.ObjectType, filter.ObjectTypes)
	excludeObjIDs := compactUniqueStrings(filter.ExcludeObjectIDs)

	args := []any{
		pgvector.NewHalfVector(queryVector),
		filter.TenantID,
		dim,
	}
	var conds []string
	conds = append(conds, "tenant_id = $2", "dimension = $3")

	if len(dbIDs) == 1 {
		args = append(args, dbIDs[0])
		conds = append(conds, fmt.Sprintf("database_id = $%d", len(args)))
	} else if len(dbIDs) > 1 {
		placeholders := make([]string, 0, len(dbIDs))
		for _, id := range dbIDs {
			args = append(args, id)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
		}
		conds = append(conds, fmt.Sprintf("database_id IN (%s)", strings.Join(placeholders, ", ")))
	}

	if len(objTypes) == 1 {
		args = append(args, objTypes[0])
		conds = append(conds, fmt.Sprintf("object_type = $%d", len(args)))
	} else if len(objTypes) > 1 {
		placeholders := make([]string, 0, len(objTypes))
		for _, typ := range objTypes {
			args = append(args, typ)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
		}
		conds = append(conds, fmt.Sprintf("object_type IN (%s)", strings.Join(placeholders, ", ")))
	}

	if len(excludeObjIDs) > 0 {
		placeholders := make([]string, 0, len(excludeObjIDs))
		for _, id := range excludeObjIDs {
			args = append(args, id)
			placeholders = append(placeholders, fmt.Sprintf("$%d", len(args)))
		}
		conds = append(conds, fmt.Sprintf("object_id NOT IN (%s)", strings.Join(placeholders, ", ")))
	}

	whereClause := "WHERE " + strings.Join(conds, " AND ")

	expandedTopK := topK * 4
	if expandedTopK < topK {
		expandedTopK = topK
	}
	if expandedTopK > 1000 {
		expandedTopK = 1000
	}

	subqueryLimitParam := len(args) + 1
	args = append(args, expandedTopK)

	outerWhere := ""
	if filter.MinScore > 0 {
		maxDistance := 1.0 - filter.MinScore
		if maxDistance < 0 {
			maxDistance = 0
		}
		args = append(args, maxDistance)
		outerWhere = fmt.Sprintf("WHERE distance <= $%d", len(args))
	}

	finalLimitParam := len(args) + 1
	args = append(args, topK)

	querySQL := fmt.Sprintf(`
		SELECT
			id, tenant_id, database_id, object_type, object_id, content, dimension,
			(1 - distance) AS score
		FROM (
			SELECT
				id, tenant_id, database_id, object_type, object_id, content, dimension,
				embedding::halfvec(%[1]d) <=> $1::halfvec(%[1]d) AS distance
			FROM ont_embeddings
			%[2]s
			ORDER BY embedding::halfvec(%[1]d) <=> $1::halfvec(%[1]d)
			LIMIT $%[3]d
		) AS candidates
		%[4]s
		ORDER BY distance ASC
		LIMIT $%[5]d
	`, dim, whereClause, subqueryLimitParam, outerWhere, finalLimitParam)

	efSearch := expandedTopK
	if efSearch < 40 {
		efSearch = 40
	}

	var hits []SearchHit
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(fmt.Sprintf("SET LOCAL hnsw.ef_search = %d", efSearch)).Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL hnsw.iterative_scan = strict_order").Error; err != nil {
			return err
		}
		return tx.Raw(querySQL, args...).Scan(&hits).Error
	})
	if err != nil && len(hits) == 0 &&
		(strings.Contains(err.Error(), "hnsw.ef_search") ||
			strings.Contains(err.Error(), "hnsw.iterative_scan")) {
		logger.GetLogger(ctx).Warnf("[OntologyVector] Retrying vector query without HNSW GUC overrides: %v", err)
		err = s.db.WithContext(ctx).Raw(querySQL, args...).Scan(&hits).Error
	}
	if err != nil {
		return nil, fmt.Errorf("search ontology embeddings: %w", err)
	}
	if hits == nil {
		hits = []SearchHit{}
	}
	return hits, nil
}

func autoHNSWIndexEnabled() bool {
	return os.Getenv("AUTO_MIGRATE") != "false"
}

func hnswIndexName(dimension int) string {
	return fmt.Sprintf("ont_embeddings_embedding_idx_%d", dimension)
}

func (s *pgStore) ensureHNSWIndex(dimension int) {
	if dimension <= 0 || !s.autoIndex {
		return
	}
	if _, seen := s.hnswSeen.LoadOrStore(dimension, struct{}{}); seen {
		return
	}
	go s.buildHNSWIndex(dimension)
}

func (s *pgStore) buildHNSWIndexInBackground(dimension int) {
	if err := s.createHNSWIndex(dimension); err != nil {
		logger.GetLogger(context.Background()).Warnf(
			"[OntologyVector] HNSW index for %d-dim embeddings: %v "+
				"(vector queries on this dimension fall back to sequential scan until built)",
			dimension, err,
		)
	}
}

type hnswIndexRow struct {
	Name  string `gorm:"column:name"`
	Valid bool   `gorm:"column:valid"`
}

func (s *pgStore) createHNSWIndex(dimension int) error {
	ctx := context.Background()
	log := logger.GetLogger(ctx)
	if dimension <= 0 {
		return nil
	}
	if dimension > maxHNSWHalfvecDimension {
		log.Warnf("[OntologyVector] No HNSW index for %d-dim embeddings: pgvector indexes halfvec up to %d dimensions",
			dimension, maxHNSWHalfvecDimension)
		return nil
	}

	name := hnswIndexName(dimension)
	predicate := fmt.Sprintf("(dimension = %d)", dimension)

	return s.db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		on := func() *gorm.DB { return conn.Session(&gorm.Session{NewDB: true}) }

		var locked bool
		if err := on().Raw("SELECT pg_try_advisory_lock(?, ?)", ontHNSWAdvisoryLockKey, dimension).
			Scan(&locked).Error; err != nil {
			return fmt.Errorf("acquire advisory lock: %w", err)
		}
		if !locked {
			log.Infof("[OntologyVector] Another process is building HNSW index for %d-dim embeddings", dimension)
			return nil
		}
		defer on().Exec("SELECT pg_advisory_unlock(?, ?)", ontHNSWAdvisoryLockKey, dimension)

		var rows []hnswIndexRow
		err := on().Raw(`
			SELECT i.indexrelid::regclass::text AS name, i.indisvalid AS valid
			FROM pg_index i
			WHERE i.indrelid = 'ont_embeddings'::regclass
			  AND pg_get_indexdef(i.indexrelid) LIKE '%USING hnsw%'
			  AND pg_get_indexdef(i.indexrelid) LIKE ?
			  AND pg_get_indexdef(i.indexrelid) LIKE '%halfvec_cosine_ops%'
			  AND (i.indpred IS NULL OR pg_get_expr(i.indpred, i.indrelid) = ?)`,
			fmt.Sprintf("%%halfvec(%d)%%", dimension), predicate).Scan(&rows).Error
		if err != nil {
			return fmt.Errorf("inspect existing HNSW indexes: %w", err)
		}
		for _, row := range rows {
			if row.Valid {
				return nil
			}
		}

		if err := on().Exec("SET statement_timeout = 0").Error; err != nil {
			return fmt.Errorf("lift statement_timeout: %w", err)
		}
		defer func() {
			if resetErr := on().Exec("RESET statement_timeout").Error; resetErr != nil {
				log.Warnf("[OntologyVector] Could not reset statement_timeout after HNSW index build: %v", resetErr)
			}
		}()

		for _, row := range rows {
			if row.Name != name {
				continue
			}
			var building int64
			if err := on().Raw("SELECT count(*) FROM pg_stat_progress_create_index WHERE relid = 'ont_embeddings'::regclass").
				Scan(&building).Error; err != nil {
				return fmt.Errorf("check in-flight index builds: %w", err)
			}
			if building > 0 {
				return nil
			}
			if err := on().Exec("DROP INDEX CONCURRENTLY IF EXISTS " + row.Name).Error; err != nil {
				return fmt.Errorf("drop invalid HNSW index %s: %w", name, err)
			}
		}

		createDDL := fmt.Sprintf(
			"CREATE INDEX CONCURRENTLY IF NOT EXISTS %s ON ont_embeddings "+
				"USING hnsw ((embedding::halfvec(%d)) halfvec_cosine_ops) "+
				"WITH (m = 16, ef_construction = 64) WHERE (dimension = %d)",
			name, dimension, dimension,
		)
		if err := on().Exec(createDDL).Error; err != nil {
			return fmt.Errorf("create HNSW index %s: %w", name, err)
		}

		var valid bool
		res := on().Raw(`SELECT indisvalid
			AND pg_get_indexdef(indexrelid) LIKE '%USING hnsw%'
			AND pg_get_indexdef(indexrelid) LIKE ?
			AND pg_get_indexdef(indexrelid) LIKE '%halfvec_cosine_ops%'
			AND (indpred IS NULL OR pg_get_expr(indpred, indrelid) = ?)
			FROM pg_index WHERE indexrelid = to_regclass(?) AND indrelid = 'ont_embeddings'::regclass`,
			fmt.Sprintf("%%halfvec(%d)%%", dimension), predicate, name).Scan(&valid)
		if res.Error != nil {
			return fmt.Errorf("verify HNSW index %s: %w", name, res.Error)
		}
		if res.RowsAffected != 1 || !valid {
			return fmt.Errorf("HNSW index %s is missing or invalid after build", name)
		}
		log.Infof("[OntologyVector] HNSW index %s for %d-dim embeddings is ready", name, dimension)
		return nil
	})
}

func compactUniqueStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, v := range values {
		trimmed := strings.TrimSpace(v)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out
}

func mergeUniqueStrings(single string, many []string) []string {
	if strings.TrimSpace(single) == "" && len(many) == 0 {
		return nil
	}
	all := make([]string, 0, len(many)+1)
	if strings.TrimSpace(single) != "" {
		all = append(all, single)
	}
	all = append(all, many...)
	return compactUniqueStrings(all)
}
