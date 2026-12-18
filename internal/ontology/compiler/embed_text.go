package compiler

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

const maxSampleValuesInText = 5

// FormatTableEmbeddingText 构造物理表用于向量化的紧凑文本描述（表名 + 列名与类型 + 描述）。
func FormatTableEmbeddingText(
	databaseName, schemaName string,
	table *types.OntologyTable,
	columns []*types.OntologyColumn,
) string {
	if table == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "database_name: %s, schema_name: %s, table_name: %s",
		strings.TrimSpace(databaseName),
		strings.TrimSpace(schemaName),
		strings.TrimSpace(table.Name),
	)
	if desc := strings.TrimSpace(table.Description); desc != "" {
		fmt.Fprintf(&b, ", table_description: %s", desc)
	}
	b.WriteString(", columns: ")
	for i, col := range columns {
		if col == nil {
			continue
		}
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "{name: %s, data_type: %s", strings.TrimSpace(col.Name), strings.TrimSpace(col.DataType))
		if desc := strings.TrimSpace(col.Description); desc != "" {
			fmt.Fprintf(&b, ", description: %s", desc)
		}
		b.WriteByte('}')
	}
	return b.String()
}

// FormatColumnEmbeddingText 构造物理列用于向量化的紧凑文本描述（列名 + 表名 + 类型 + 描述 + 样本值）。
func FormatColumnEmbeddingText(
	databaseName, schemaName, tableName string,
	column *types.OntologyColumn,
) string {
	if column == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "database_name: %s, schema_name: %s, table_name: %s, column_name: %s, data_type: %s",
		strings.TrimSpace(databaseName),
		strings.TrimSpace(schemaName),
		strings.TrimSpace(tableName),
		strings.TrimSpace(column.Name),
		strings.TrimSpace(column.DataType),
	)
	if desc := strings.TrimSpace(column.Description); desc != "" {
		fmt.Fprintf(&b, ", column_description: %s", desc)
	}
	if strings.TrimSpace(column.PIIPolicy) != types.OntologyPIIPolicyBlock {
		samples := parseSampleValueStrings(column.SampleValues, maxSampleValuesInText)
		if len(samples) > 0 {
			fmt.Fprintf(&b, ", sample_values: %s", strings.Join(samples, ", "))
		}
	}
	return b.String()
}

// FormatTermEmbeddingText 构造业务术语写入向量库的可检索文本。
func FormatTermEmbeddingText(term *types.OntologyTerm) string {
	if term == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "term_name: %s", strings.TrimSpace(term.Name))
	if disp := strings.TrimSpace(term.DisplayName); disp != "" && disp != strings.TrimSpace(term.Name) {
		fmt.Fprintf(&b, ", display_name: %s", disp)
	}
	if desc := strings.TrimSpace(term.Description); desc != "" {
		fmt.Fprintf(&b, ", description: %s", desc)
	}
	if len(term.Synonyms) > 0 {
		syns := make([]string, 0, len(term.Synonyms))
		for _, s := range term.Synonyms {
			if st := strings.TrimSpace(s); st != "" {
				syns = append(syns, st)
			}
		}
		if len(syns) > 0 {
			fmt.Fprintf(&b, ", synonyms: %s", strings.Join(syns, ", "))
		}
	}
	return b.String()
}

// FormatColumnAttributeEmbeddingText 构造列属性语义节点写入向量库的可检索文本。
func FormatColumnAttributeEmbeddingText(
	term *types.OntologyTerm,
	attr *types.OntologyColumnAttribute,
	table *types.OntologyTable,
	col *types.OntologyColumn,
) string {
	if attr == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "attribute: %s", strings.TrimSpace(attr.Name))
	if term != nil && strings.TrimSpace(term.Name) != "" {
		fmt.Fprintf(&b, ", term: %s", strings.TrimSpace(term.Name))
	}
	if table != nil && col != nil {
		fmt.Fprintf(&b, ", column: %s.%s", strings.TrimSpace(table.Name), strings.TrimSpace(col.Name))
		if strings.TrimSpace(col.DataType) != "" {
			fmt.Fprintf(&b, " (%s)", strings.TrimSpace(col.DataType))
		}
	}
	if desc := strings.TrimSpace(attr.Description); desc != "" {
		fmt.Fprintf(&b, ", description: %s", desc)
	} else if col != nil && strings.TrimSpace(col.Description) != "" {
		fmt.Fprintf(&b, ", description: %s", strings.TrimSpace(col.Description))
	}
	return b.String()
}

// FormatSQLAttributeEmbeddingText 构造标准指标口径写入向量库的可检索文本。
func FormatSQLAttributeEmbeddingText(
	term *types.OntologyTerm,
	attr *types.OntologySQLAttribute,
) string {
	if attr == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "sql_attribute: %s", strings.TrimSpace(attr.Name))
	if term != nil && strings.TrimSpace(term.Name) != "" {
		fmt.Fprintf(&b, ", term: %s", strings.TrimSpace(term.Name))
	}
	if desc := strings.TrimSpace(attr.Description); desc != "" {
		fmt.Fprintf(&b, ", description: %s", desc)
	}
	if expr := strings.TrimSpace(attr.SQLExpression); expr != "" {
		fmt.Fprintf(&b, ", sql: %s", expr)
	}
	return b.String()
}

func parseSampleValueStrings(raw types.JSON, limit int) []string {
	if len(raw) == 0 || limit <= 0 {
		return nil
	}
	var vals []any
	if err := json.Unmarshal(raw, &vals); err != nil || len(vals) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(vals), limit))
	for _, v := range vals {
		if len(out) >= limit {
			break
		}
		if v == nil {
			continue
		}
		out = append(out, fmt.Sprint(v))
	}
	return out
}
