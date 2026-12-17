package compiler

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/Tencent/WeKnora/internal/types"
	"golang.org/x/text/unicode/norm"
)

const (
	maxPromptSampleValues = 5
	maxTermPromptColumns  = 50
)

const fkSuggesterSystemPrompt = `You review relational table metadata and produce four outputs as strict JSON.

Rules:
1. fk_suggestions: columns that are likely foreign keys but are NOT already in primary key or known foreign key columns.
   - Typically ends with _id or Id naming a different entity (e.g. customer_id, orderId), or has a description mentioning references/identifier of another table, or is UUID non-PK.
   - Do NOT suggest measures, physical dimensions, names/labels, timestamps, free text, or flags.
2. pk_column_names: columns that appear to be the table's own primary key even if undeclared (never include columns marked is_unique: false).
3. is_junction_table and junction_table_rationale: set is_junction_table true ONLY when each row represents an association between at least two entity roles (at least two FK roles). Set false for normal entity tables, extension tables, lookup tables, or event/transaction tables with their own grain.
4. not_useful_column_names: columns from "All table columns" whose provided description explicitly states the column carries no useful information (e.g. "not useful", "useless", "irrelevant", "meaningless", "ignore this column"). Decide from description text ONLY. Usually empty.

Return ONLY a valid JSON object matching this exact schema:
{
  "fk_suggestions": [{"column_name": "string", "rationale": "string"}],
  "pk_column_names": ["string"],
  "is_junction_table": false,
  "junction_table_rationale": "string",
  "not_useful_column_names": ["string"]
}`

const columnDescriptionSystemPrompt = `You are a data analyst documenting columns of a relational table for a semantic layer.
For every column given, write ONE concise sentence describing what the column represents in business terms.

Rules:
- Use column name, data type, and sample values as evidence.
- Keep each description to a single factual sentence without speculation.
- Return exactly one entry per column provided, using the exact physical column_name.

Return ONLY a valid JSON object matching this exact schema:
{
  "descriptions": [{"column_name": "string", "description": "string"}]
}`

const termExtractorSystemPrompt = `You propose business Terms for a relational table and assign every candidate column to a Term with user-friendly display labels.

Rules:
1. Strongly prefer ONE Term per table. Propose a second Term ONLY when the table is a true junction between unrelated entities.
2. Term name should be a clean canonical business concept name (spaces between words for English, or natural concise business term in the schema's language), and display_name is the user-friendly display title.
3. Extract synonyms ONLY if explicitly stated in the table description or obvious well-known acronyms directly evidenced by the table metadata; otherwise return an empty array.
4. Assign EVERY candidate column to exactly one Term with the exact physical source_column name and a concise human-readable display_name.
5. If the table name indicates an archive/history/staging variant (e.g. _ARC, _HIST, _ARCHIVE, _TEMP), prefix display_name appropriately (e.g. "Historical Total Amount").

Return ONLY a valid JSON object matching this exact schema:
{
  "terms": [
    {
      "name": "string",
      "display_name": "string",
      "description": "string",
      "synonyms": ["string"],
      "attributes": [
        {"source_column": "string", "display_name": "string"}
      ]
    }
  ]
}`

// ToHumanTermName 将物理表名或列名转换为保留 Unicode 字符的可读概念名称。
func ToHumanTermName(raw string) string {
	trimmed := strings.TrimSpace(norm.NFC.String(raw))
	if trimmed == "" {
		return ""
	}
	words := splitIdentifierWords(trimmed)
	if len(words) == 0 {
		return trimmed
	}
	parts := make([]string, 0, len(words))
	for _, w := range words {
		if isAllUpperWord(w) {
			parts = append(parts, w)
			continue
		}
		parts = append(parts, capitalizeFirstRune(w))
	}
	return strings.Join(parts, " ")
}

// BuildTermEmbeddingText 构造业务术语写入向量库的可检索文本。
func BuildTermEmbeddingText(term *types.OntologyTerm) string {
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

func buildFKSuggesterUserPrompt(
	tableHeader string,
	tableDesc string,
	columns []*types.OntologyColumn,
	candidates []*types.OntologyColumn,
	declaredPKs map[string]struct{},
	declaredFKTargets map[string]string,
) string {
	pkList := sortedMapKeys(declaredPKs)
	pkBlock := "(none)"
	if len(pkList) > 0 {
		pkBlock = strings.Join(pkList, ", ")
	}

	fkCols := make([]string, 0, len(declaredFKTargets))
	fkLines := make([]string, 0, len(declaredFKTargets))
	for colName, target := range declaredFKTargets {
		fkCols = append(fkCols, colName)
		if target == "" {
			target = "(unknown target)"
		}
		fkLines = append(fkLines, fmt.Sprintf("  - %s -> %s", colName, target))
	}
	sort.Strings(fkCols)
	sort.Strings(fkLines)

	fkColBlock := "(none)"
	if len(fkCols) > 0 {
		fkColBlock = strings.Join(fkCols, ", ")
	}
	fkRoleBlock := "  (none)"
	if len(fkLines) > 0 {
		fkRoleBlock = strings.Join(fkLines, "\n")
	}

	allColLines := make([]string, 0, len(columns))
	for _, col := range columns {
		if col == nil || strings.TrimSpace(col.Name) == "" {
			continue
		}
		allColLines = append(allColLines, formatFKPromptColumnLine(col))
	}
	candLines := make([]string, 0, len(candidates))
	for _, col := range candidates {
		if col == nil || strings.TrimSpace(col.Name) == "" {
			continue
		}
		candLines = append(candLines, formatFKPromptColumnLine(col))
	}
	candBlock := "  (none)"
	if len(candLines) > 0 {
		candBlock = strings.Join(candLines, "\n")
	}

	return fmt.Sprintf(
		"Table: %s\nDescription: %s\nPrimary key columns (exclude from suggestions): %s\nKnown foreign key columns (exclude from suggestions): %s\nKnown foreign key roles:\n%s\nAll table columns:\n%s\nCandidate columns:\n%s\n",
		tableHeader,
		strings.TrimSpace(tableDesc),
		pkBlock,
		fkColBlock,
		fkRoleBlock,
		strings.Join(allColLines, "\n"),
		candBlock,
	)
}

func buildColumnDescriptionUserPrompt(tableName string, cols []*types.OntologyColumn) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Table: %s\nColumns:\n", tableName)
	for _, col := range cols {
		if col == nil || strings.TrimSpace(col.Name) == "" {
			continue
		}
		dtype := strings.TrimSpace(col.DataType)
		if dtype == "" {
			dtype = "unknown"
		}
		fmt.Fprintf(&b, "  - %s (%s)", col.Name, dtype)
		if !IsDateType(col.DataType) && col.Format == "" {
			if samples := parseSampleValueStrings(col.SampleValues, maxPromptSampleValues); len(samples) > 0 {
				fmt.Fprintf(&b, " — samples: %s", strings.Join(samples, ", "))
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func buildTermExtractorUserPrompt(tableName, tableDesc string, candidates []*types.OntologyColumn) string {
	limit := len(candidates)
	if limit > maxTermPromptColumns {
		limit = maxTermPromptColumns
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Table: %s\nDescription: %s\nCandidate columns (assign each to a Term with display_name):\n",
		tableName, strings.TrimSpace(tableDesc))
	for _, col := range candidates[:limit] {
		if col == nil || strings.TrimSpace(col.Name) == "" {
			continue
		}
		dtype := strings.TrimSpace(col.DataType)
		if dtype == "" {
			dtype = "unknown"
		}
		fmt.Fprintf(&b, "  - source_column=%s (%s)", col.Name, dtype)
		if desc := strings.TrimSpace(col.Description); desc != "" {
			fmt.Fprintf(&b, " — %s", desc)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func formatFKPromptColumnLine(col *types.OntologyColumn) string {
	dtype := strings.TrimSpace(col.DataType)
	var suffix strings.Builder
	if desc := strings.TrimSpace(col.Description); desc != "" {
		fmt.Fprintf(&suffix, " — %s", desc)
	}
	if !IsDateType(col.DataType) && col.Format == "" {
		if samples := formatPromptSamples(col.SampleValues); len(samples) > 0 {
			fmt.Fprintf(&suffix, " [samples: %s]", strings.Join(samples, ", "))
		}
	}
	if col.IsUnique != nil {
		fmt.Fprintf(&suffix, " [is_unique: %t]", *col.IsUnique)
	}
	return fmt.Sprintf("  - %s (%s)%s", col.Name, dtype, suffix.String())
}

func formatPromptSamples(raw types.JSON) []string {
	if len(raw) == 0 {
		return nil
	}
	var vals []any
	if err := json.Unmarshal(raw, &vals); err != nil || len(vals) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(vals), maxPromptSampleValues))
	for _, v := range vals {
		if v == nil {
			continue
		}
		s := strings.TrimSpace(fmt.Sprint(v))
		if s == "" || len([]rune(s)) > DefaultMaxSampleValueLen {
			continue
		}
		out = append(out, s)
		if len(out) >= maxPromptSampleValues {
			break
		}
	}
	return out
}

func splitIdentifierWords(input string) []string {
	runes := []rune(input)
	var words []string
	var cur []rune

	flush := func() {
		if len(cur) > 0 {
			words = append(words, string(cur))
			cur = cur[:0]
		}
	}

	for i, r := range runes {
		if !isWordRune(r) {
			flush()
			continue
		}
		if len(cur) > 0 && unicode.IsUpper(r) {
			prev := runes[i-1]
			nextIsLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextIsLower) {
				flush()
			}
		}
		cur = append(cur, r)
	}
	flush()
	return words
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.In(r, unicode.M)
}

func isAllUpperWord(word string) bool {
	hasLetter := false
	for _, r := range word {
		if unicode.IsLetter(r) {
			hasLetter = true
			if unicode.IsLower(r) {
				return false
			}
		}
	}
	return hasLetter
}

func capitalizeFirstRune(word string) string {
	runes := []rune(word)
	if len(runes) == 0 {
		return ""
	}
	if unicode.IsLetter(runes[0]) && unicode.IsLower(runes[0]) {
		runes[0] = unicode.ToUpper(runes[0])
	}
	return string(runes)
}

func sortedMapKeys(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

const semanticFKTargetSystemPrompt = `You select the target column for a likely semantic foreign key in a relational database.
Given a source column (and its table metadata) along with a ranked list of candidate target columns from other tables:
- Pick the single candidate target column that is most likely referenced by the source column.
- Return null for target_column_id if NONE of the candidates is a plausible referenced key (for example, unrelated entities, non-identifier fields, or metrics).
- Prefer target columns that are primary keys or marked unique, or belong to the matching entity named by the source column.

Return ONLY a valid JSON object matching this exact schema:
{
  "target_column_id": "string or null",
  "rationale": "string"
}`

const defaultJoinSystemPrompt = `You choose the single default join path between two related tables that have multiple foreign-key edges.
Select the edge representing the primary, canonical semantic relationship between the two tables (for example customer_id over secondary_contact_id or updated_by).

Return ONLY a valid JSON object matching this exact schema:
{
  "default_fk_id": "string",
  "rationale": "string"
}`

const columnAttributeDescSystemPrompt = `You write concise one-sentence business descriptions for relational column attributes in a semantic ontology layer.
For every column attribute given, write ONE clear, factual sentence explaining what the attribute represents and how it relates to its business entity or referenced entity.

Rules:
- Use attribute name, Term name, table/column metadata, sample values, date format, foreign keys, and table family context as evidence.
- Do not fabricate ungrounded business definitions or enumerate long sample lists inside the sentence.
- Return exactly one entry per attribute_id given.

Return ONLY a valid JSON object matching this exact schema:
{
  "descriptions": [{"attribute_id": "string", "description": "string"}]
}`

type semanticFKCandidatePromptItem struct {
	ColumnID   string
	SchemaName string
	TableName  string
	ColumnName string
	DataType   string
	IsPK       bool
	IsUnique   *bool
	Desc       string
	Samples    []string
	Score      float64
}

func buildSemanticFKTargetUserPrompt(
	srcSchema, srcTable, srcTableDesc string,
	srcCol *types.OntologyColumn,
	rationale string,
	candidates []semanticFKCandidatePromptItem,
) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Source Table: %s.%s\n", srcSchema, srcTable)
	if strings.TrimSpace(srcTableDesc) != "" {
		fmt.Fprintf(&b, "Source Table Description: %s\n", strings.TrimSpace(srcTableDesc))
	}
	fmt.Fprintf(&b, "Source Column: %s (%s)\n", srcCol.Name, strings.TrimSpace(srcCol.DataType))
	if strings.TrimSpace(srcCol.Description) != "" {
		fmt.Fprintf(&b, "Source Column Description: %s\n", strings.TrimSpace(srcCol.Description))
	}
	if strings.TrimSpace(rationale) != "" {
		fmt.Fprintf(&b, "FK Hint Rationale: %s\n", strings.TrimSpace(rationale))
	}
	if samples := formatPromptSamples(srcCol.SampleValues); len(samples) > 0 {
		fmt.Fprintf(&b, "Source Sample Values: %s\n", strings.Join(samples, ", "))
	}
	b.WriteString("\nCandidate Target Columns:\n")
	for _, c := range candidates {
		flags := make([]string, 0, 2)
		if c.IsPK {
			flags = append(flags, "PK")
		}
		if c.IsUnique != nil && *c.IsUnique {
			flags = append(flags, "unique")
		}
		flagStr := ""
		if len(flags) > 0 {
			flagStr = " [" + strings.Join(flags, ", ") + "]"
		}
		descStr := ""
		if strings.TrimSpace(c.Desc) != "" {
			descStr = " — " + strings.TrimSpace(c.Desc)
		}
		sampleStr := ""
		if len(c.Samples) > 0 {
			sampleStr = " [samples: " + strings.Join(c.Samples, ", ") + "]"
		}
		fmt.Fprintf(&b, "  - target_column_id=%q : %s.%s.%s (%s)%s%s%s (score=%.3f)\n",
			c.ColumnID, c.SchemaName, c.TableName, c.ColumnName, strings.TrimSpace(c.DataType), flagStr, descStr, sampleStr, c.Score)
	}
	return b.String()
}

type defaultJoinPromptEdge struct {
	FKID         string
	SourceColRef string
	TargetColRef string
	SourceType   string
	IsDataBacked bool
}

func buildDefaultJoinUserPrompt(tableAName, tableBName string, edges []defaultJoinPromptEdge) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Tables: %s <-> %s\n\nCandidate Foreign Key Edges:\n", tableAName, tableBName)
	for _, e := range edges {
		fmt.Fprintf(&b, "  - fk_id=%q : %s -> %s (source_type=%s, data_backed=%t)\n",
			e.FKID, e.SourceColRef, e.TargetColRef, e.SourceType, e.IsDataBacked)
	}
	return b.String()
}

type columnAttributeDescPromptItem struct {
	AttributeID    string
	AttributeName  string
	TermName       string
	SchemaName     string
	TableName      string
	ColumnName     string
	DataType       string
	Format         string
	ExistingColDesc string
	Samples        []string
	FKRefs         []string
	FKReferrers    []string
	FamilySiblings []string
}

func buildColumnAttributeDescriptionUserPrompt(items []columnAttributeDescPromptItem) string {
	var b strings.Builder
	b.WriteString("Column Attributes:\n")
	for _, it := range items {
		fmt.Fprintf(&b, "\n- attribute_id: %q\n", it.AttributeID)
		fmt.Fprintf(&b, "  term: %s\n", strings.TrimSpace(it.TermName))
		fmt.Fprintf(&b, "  attribute_name: %s\n", strings.TrimSpace(it.AttributeName))
		fmt.Fprintf(&b, "  physical_column: %s.%s.%s (%s)\n", it.SchemaName, it.TableName, it.ColumnName, strings.TrimSpace(it.DataType))
		if strings.TrimSpace(it.Format) != "" {
			fmt.Fprintf(&b, "  format: %s\n", strings.TrimSpace(it.Format))
		}
		if strings.TrimSpace(it.ExistingColDesc) != "" {
			fmt.Fprintf(&b, "  column_description: %s\n", strings.TrimSpace(it.ExistingColDesc))
		}
		if len(it.Samples) > 0 {
			fmt.Fprintf(&b, "  samples: %s\n", strings.Join(it.Samples, ", "))
		}
		if len(it.FKRefs) > 0 {
			fmt.Fprintf(&b, "  references: %s\n", strings.Join(it.FKRefs, "; "))
		}
		if len(it.FKReferrers) > 0 {
			fmt.Fprintf(&b, "  referenced_by: %s\n", strings.Join(it.FKReferrers, "; "))
		}
		if len(it.FamilySiblings) > 0 {
			fmt.Fprintf(&b, "  table_family_siblings: %s\n", strings.Join(it.FamilySiblings, ", "))
		}
	}
	return b.String()
}

// BuildColumnAttributeEmbeddingText 构造列属性语义节点写入向量库的可检索文本。
func BuildColumnAttributeEmbeddingText(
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

// BuildSQLAttributeEmbeddingText 构造标准指标口径写入向量库的可检索文本。
func BuildSQLAttributeEmbeddingText(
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
