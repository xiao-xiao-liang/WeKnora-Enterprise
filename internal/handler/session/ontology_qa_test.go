package session

import (
	"encoding/json"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOntologyQARequest_ParseAndPassthrough(t *testing.T) {
	raw := `{
		"query": "统计上月下单金额前十的客户",
		"agent_enabled": true,
		"agent_id": "builtin-data-ontology",
		"ontology_database_ids": ["db-1", "db-2", "db-1"],
		"mentioned_items": [
			{"id": "db-2", "name": "财务库", "type": "ontology_database"},
			{"id": "db-3", "name": "CRM库", "type": "ontology_database"},
			{"id": "kb-1", "name": "文档库", "type": "kb"}
		]
	}`

	var req CreateKnowledgeQARequest
	require.NoError(t, json.Unmarshal([]byte(raw), &req))
	assert.Equal(t, []string{"db-1", "db-2", "db-1"}, req.OntologyDatabaseIDs)

	merged := dedupRequestStrings(append(req.OntologyDatabaseIDs, mentionedIDsByType(req.MentionedItems, "ontology_database")...))
	assert.Equal(t, []string{"db-1", "db-2", "db-3"}, merged)

	rc := &qaRequestContext{
		query:               req.Query,
		session:             &types.Session{ID: "sess-ont-1"},
		assistantMessage:    &types.Message{ID: "msg-ont-1"},
		ontologyDatabaseIDs: merged,
	}
	qaReq := rc.buildQARequest()
	assert.Equal(t, []string{"db-1", "db-2", "db-3"}, qaReq.OntologyDatabaseIDs)
}
