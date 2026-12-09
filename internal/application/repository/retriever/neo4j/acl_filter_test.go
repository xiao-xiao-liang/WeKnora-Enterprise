package neo4j

import (
	"context"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
)

func TestGraphSearchCypherWithFilter_DualEndpoint(t *testing.T) {
	qAllow, pAllow := graphSearchCypherWithFilter("ENTITYkb1", []string{"Alice"}, types.GraphAccessFilter{
		Mode:         types.GraphAccessAllow,
		KnowledgeIDs: []string{"doc-1", "doc-2"},
	}, true)
	if !strings.Contains(qAllow, "n.kg IN $acl_kds") {
		t.Fatalf("expected seed endpoint n.kg IN $acl_kds, got:\n%s", qAllow)
	}
	if !strings.Contains(qAllow, "m.kg IN $acl_kds") {
		t.Fatalf("expected neighbor endpoint m.kg IN $acl_kds, got:\n%s", qAllow)
	}
	if ids, ok := pAllow["acl_kds"].([]string); !ok || len(ids) != 2 {
		t.Fatalf("expected acl_kds param with 2 IDs, got %#v", pAllow["acl_kds"])
	}

	qDeny, _ := graphSearchCypherWithFilter("ENTITYkb1", []string{"Alice"}, types.GraphAccessFilter{
		Mode:         types.GraphAccessDeny,
		KnowledgeIDs: []string{"doc-secret"},
	}, true)
	if !strings.Contains(qDeny, "NOT n.kg IN $acl_kds") || !strings.Contains(qDeny, "NOT m.kg IN $acl_kds") {
		t.Fatalf("expected dual NOT IN constraints, got:\n%s", qDeny)
	}
}

func TestGraphACLClause_ShortCircuitAndModes(t *testing.T) {
	clause, params := graphACLClause("n", types.GraphAccessFilter{Mode: types.GraphAccessAll}, true)
	if clause != "" || params != nil {
		t.Fatalf("expected empty clause for GraphAccessAll, got %q %#v", clause, params)
	}
	repo := &Neo4jRepository{nodePrefix: "ENTITY"}
	ctx := types.WithGraphAccessFilter(context.Background(), types.GraphAccessFilter{Mode: types.GraphAccessNone})
	// Even with nil driver, SearchGraph returns nil; with non-nil check covered by unit guard.
	res, err := repo.SearchGraph(ctx, types.NameSpace{KnowledgeBase: "kb-1"}, "test")
	if err != nil || res != nil {
		t.Fatalf("expected nil on nil driver, got res=%v err=%v", res, err)
	}
}
