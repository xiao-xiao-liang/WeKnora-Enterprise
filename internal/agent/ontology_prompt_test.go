package agent

import (
	"testing"

	"github.com/Tencent/WeKnora/internal/modelcontext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOntologyPrompt_ToolGuidanceAndRuntimeContext(t *testing.T) {
	t.Run("tool guidance includes ontology workflow only when ontology tools are present", func(t *testing.T) {
		withOntology := formatToolGuidance([]string{"ontology_retrieve", "ontology_run_sql", "ontology_submit"})
		assert.Contains(t, withOntology, "ontology_retrieve")
		assert.Contains(t, withOntology, "purpose=\"information\"")
		assert.Contains(t, withOntology, "ontology_run_sql")
		assert.Contains(t, withOntology, "ontology_submit")
		assert.Contains(t, withOntology, "ECharts")
		assert.Contains(t, withOntology, "ASCII")
		assert.Contains(t, withOntology, "database_id")

		withoutOntology := formatToolGuidance([]string{"search_knowledge", "thinking"})
		assert.NotContains(t, withoutOntology, "ontology_retrieve")
		assert.NotContains(t, withoutOntology, "ontology_submit")
		assert.NotContains(t, withoutOntology, "ECharts")
	})

	t.Run("runtime_context renders escaped bound_ontology_databases", func(t *testing.T) {
		engine := &AgentEngine{
			modelContext: modelcontext.NewRegistry(true),
		}
		engine.SetOntologyDatabases([]*OntologyDatabaseInfo{
			{
				ID:            "db-sales-1",
				Name:          `Sales "Core" <Prod>`,
				Dialect:       "postgres",
				CompileStatus: "ready",
				Description:   "订单与营收事实表 & 客户维度",
			},
			nil,
			{ID: "   ", Name: "ignored"},
		})

		rendered := engine.RenderUserTurnContent("sess-ont-1", "上个月总销售额是多少？")
		require.Contains(t, rendered, `<bound_ontology_databases scope="authoritative_for_this_turn">`)
		assert.Contains(t, rendered, `<database id="db-sales-1" name="Sales &quot;Core&quot; &lt;Prod&gt;" dialect="postgres" compile_status="ready">`)
		assert.Contains(t, rendered, `<description>订单与营收事实表 &amp; 客户维度</description>`)
		assert.NotContains(t, rendered, `name="ignored"`)
		assert.Contains(t, rendered, "上个月总销售额是多少？")
	})

	t.Run("runtime_context omits bound_ontology_databases when empty", func(t *testing.T) {
		engine := &AgentEngine{
			modelContext: modelcontext.NewRegistry(true),
		}
		rendered := engine.RenderUserTurnContent("sess-ont-2", "hello")
		assert.NotContains(t, rendered, "bound_ontology_databases")
	})
}
