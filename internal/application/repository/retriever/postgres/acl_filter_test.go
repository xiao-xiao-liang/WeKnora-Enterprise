package postgres

import (
	"context"
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/require"
)

func TestKeywordsRetrieveExcludesDeniedKnowledgeIDs(t *testing.T) {
	repo, mock := newKeywordTestRepository(t)
	mock.ExpectQuery(regexp.QuoteMeta(keywordScoreFunctionSQL)).
		WillReturnRows(sqlmock.NewRows([]string{"score_function"}).AddRow("paradedb.score"))

	params := types.RetrieveParams{
		RetrieverType:       types.KeywordsRetrieverType,
		Query:               "secret policy",
		TopK:                5,
		KnowledgeBaseIDs:    []string{"kb-1"},
		ExcludeKnowledgeIDs: []string{"k-denied-1", "k-denied-2"},
	}

	query := `SELECT paradedb\.score\(id\) as score,.*` +
		`FROM "embeddings" WHERE "knowledge_base_id" = \$1.*` +
		`"knowledge_id" NOT IN \(\$2,\$3\).*` +
		`content \|\|\| \$4.*` +
		`ORDER BY "score" DESC LIMIT \$6`
	mock.ExpectQuery(query).
		WithArgs("kb-1", "k-denied-1", "k-denied-2", params.Query, true, 5).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id", "score",
		}).AddRow(1, "chunk-ok", "k-allowed", "kb-1", "", 12.5))

	results, err := repo.Retrieve(context.Background(), params)
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Len(t, results[0].Results, 1)
	require.Equal(t, "k-allowed", results[0].Results[0].KnowledgeID)
}

func TestVectorRetrieveExcludesDeniedKnowledgeIDs(t *testing.T) {
	repo, mock := newKeywordTestRepository(t)

	params := types.RetrieveParams{
		RetrieverType:       types.VectorRetrieverType,
		Embedding:           []float32{0.1, 0.2, 0.3},
		Threshold:           0.5,
		TopK:                5,
		KnowledgeBaseIDs:    []string{"kb-1"},
		ExcludeKnowledgeIDs: []string{"k-denied-1", "k-denied-2"},
	}

	mock.ExpectBegin()
	mock.ExpectExec(regexp.QuoteMeta("SET LOCAL hnsw.ef_search = 100")).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(regexp.QuoteMeta("SET LOCAL hnsw.iterative_scan = strict_order")).
		WillReturnResult(sqlmock.NewResult(0, 0))

	query := `SELECT\s+id, content, source_id, source_type, chunk_id, knowledge_id, knowledge_base_id, tag_id,.*` +
		`WHERE dimension = \$2 AND knowledge_base_id IN \(\$3\) AND knowledge_id NOT IN \(\$4, \$5\) AND \(is_enabled IS NULL OR is_enabled = \$6\)`
	mock.ExpectQuery(query).
		WithArgs(sqlmock.AnyArg(), 3, "kb-1", "k-denied-1", "k-denied-2", true, 100, float64(0.5), 5).
		WillReturnRows(sqlmock.NewRows([]string{
			"id", "content", "source_id", "source_type", "chunk_id", "knowledge_id", "knowledge_base_id", "tag_id", "score",
		}).AddRow(1, "allowed text", "src-1", 0, "chunk-ok", "k-allowed", "kb-1", "", 0.91))
	mock.ExpectCommit()

	results, err := repo.Retrieve(context.Background(), params)
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.Len(t, results[0].Results, 1)
	require.Equal(t, "k-allowed", results[0].Results[0].KnowledgeID)
}
