package compiler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Tencent/WeKnora/internal/logger"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/pii"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
)

const (
	// DefaultProfileSampleLimit 是每张表数据画像默认抽样行数上限。
	DefaultProfileSampleLimit = connector.DefaultSampleLimit // 1000
	// DefaultLowCardinalityMax 是触发低基数枚举高频采集的最大基数阈值。
	DefaultLowCardinalityMax = 30
	// DefaultSampleTopN 是普通列在 sample_values 中保留的最多高频样本条数。
	DefaultSampleTopN = 5
	// DefaultKeyDistinctValuesLimit 是疑似主外键列在 distinct_values 中保留的底部有序唯一值个数。
	DefaultKeyDistinctValuesLimit = 20
	// DefaultMaxSampleValueLen 是持久化字符串样本值的最大字符长度。
	DefaultMaxSampleValueLen = 30
	// UniqueRatioThreshold 是判定列是否近似唯一的去重率阈值。
	UniqueRatioThreshold = 0.95
	// ProfileCountNullBatchSize 是合并全 NULL 列探针时单条 COUNT(col) 查询的列数上限。
	ProfileCountNullBatchSize = connector.DefaultCountBatchSize // 500
	maxJSONKeysSampled        = 20
)

var (
	lobTypeTokens = []string{
		"bytea", "blob", "tinyblob", "mediumblob", "longblob",
		"binary", "varbinary", "clob", "nclob", "image",
		"geometry", "geography", "tsvector", "halfvec", "vector",
		"bit varying",
	}
	textSampleTypeTokens    = []string{"char", "text", "string", "clob", "enum", "varchar"}
	excludedSampleTypeToken = []string{"date", "time", "timestamp", "datetime", "uuid"}
	intTypeTokens           = []string{"int", "integer", "bigint", "smallint", "tinyint", "mediumint", "numeric", "decimal", "number"}
	nonKeyTypeTokens        = []string{"bool", "float", "double", "real", "json", "date", "time", "timestamp"}
	dateNameHints           = []string{"date", "_dt", "ymd", "day", "time", "birth"}
)

// ProfileConfig 定义单表 SQL 数据画像的参数与持久化依赖。
type ProfileConfig struct {
	CatalogRepo       interfaces.OntologyCatalogRepository
	SampleLimit       int
	LowCardinalityMax int
	KeyDistinctLimit  int
	ProbeDistinct     *bool
	KeyColumnNames    []string
	Now               func() time.Time
}

// ColumnProfile 表示单列的数据画像统计结果。
type ColumnProfile struct {
	ColumnID       string   `json:"column_id"`
	ColumnName     string   `json:"column_name"`
	SampledNonNull int      `json:"sampled_non_null"`
	DistinctCount  int      `json:"distinct_count"`
	DistinctRatio  *float64 `json:"distinct_ratio,omitempty"`
	IsUnique       *bool    `json:"is_unique,omitempty"`
	Format         string   `json:"format,omitempty"`
	PIIType        string   `json:"pii_type,omitempty"`
	PIIPolicy      string   `json:"pii_policy,omitempty"`
	SampleValues   []any    `json:"sample_values,omitempty"`
	DistinctValues []any    `json:"distinct_values,omitempty"`
	AllNull        bool     `json:"all_null"`
	SkippedLOB     bool     `json:"skipped_lob"`
}

// TableProfileResult 汇总单张表画像后的统计信息与各列结果。
type TableProfileResult struct {
	TableID          string                    `json:"table_id"`
	SampledRows      int                       `json:"sampled_rows"`
	Profiles         map[string]*ColumnProfile `json:"profiles"`
	AllNullColumns   []string                  `json:"all_null_columns,omitempty"`
	ProbedKeyColumns []string                  `json:"probed_key_columns,omitempty"`
}

// IsLargeObjectType 判断数据类型是否为大对象、二进制、空间或向量等应跳过全行抽样的类型。
func IsLargeObjectType(dataType string) bool {
	lowered := strings.ToLower(strings.TrimSpace(dataType))
	if lowered == "" {
		return false
	}
	for _, token := range lobTypeTokens {
		if strings.Contains(lowered, token) {
			return true
		}
	}
	return false
}

// ProfileTable 对单张物理表执行只读 SQL 抽样、唯一率计算、低基数枚举采集、
// 500 列批量全空探针、日期格式推断及主外键有序值域采集，并写回 ont_columns。
func ProfileTable(
	ctx context.Context,
	conn connector.Connector,
	schemaName string,
	table *types.OntologyTable,
	columns []*types.OntologyColumn,
	cfg ProfileConfig,
) (*TableProfileResult, error) {
	if conn == nil {
		return nil, errors.New("ontology profile: connector is required")
	}
	if table == nil || strings.TrimSpace(table.Name) == "" {
		return nil, errors.New("ontology profile: valid table is required")
	}

	sampleLimit := cfg.SampleLimit
	if sampleLimit <= 0 || sampleLimit > DefaultProfileSampleLimit {
		sampleLimit = DefaultProfileSampleLimit
	}
	lowCardMax := cfg.LowCardinalityMax
	if lowCardMax <= 0 {
		lowCardMax = DefaultLowCardinalityMax
	}
	keyDistinctLimit := cfg.KeyDistinctLimit
	if keyDistinctLimit <= 0 {
		keyDistinctLimit = DefaultKeyDistinctValuesLimit
	}
	probeDistinct := true
	if cfg.ProbeDistinct != nil {
		probeDistinct = *cfg.ProbeDistinct
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn().UTC()

	result := &TableProfileResult{
		TableID:  table.ID,
		Profiles: make(map[string]*ColumnProfile, len(columns)),
	}

	sampleColNames := make([]string, 0, len(columns))
	colByName := make(map[string]*types.OntologyColumn, len(columns))
	for _, col := range columns {
		if col == nil || strings.TrimSpace(col.Name) == "" {
			continue
		}
		colByName[col.Name] = col
		prof := &ColumnProfile{
			ColumnID:   col.ID,
			ColumnName: col.Name,
		}
		if IsLargeObjectType(col.DataType) {
			prof.SkippedLOB = true
			result.Profiles[col.Name] = prof
			continue
		}
		sampleColNames = append(sampleColNames, col.Name)
		result.Profiles[col.Name] = prof
	}

	if len(sampleColNames) == 0 {
		return result, nil
	}

	sampleRes, err := conn.SampleTable(ctx, schemaName, table.Name, sampleColNames, sampleLimit)
	if err != nil {
		return nil, fmt.Errorf("sample table %s.%s: %w", schemaName, table.Name, err)
	}
	if sampleRes == nil || len(sampleRes.Rows) == 0 {
		return result, nil
	}
	result.SampledRows = len(sampleRes.Rows)

	var nullSampleCols []string
	for _, colName := range sampleColNames {
		col := colByName[colName]
		prof := result.Profiles[colName]

		nonNullValues := extractColumnNonNullValues(sampleRes.Rows, colName)
		prof.SampledNonNull = len(nonNullValues)

		if !col.PIICertified {
			det := pii.DetectColumn(col.Name, col.DataType, nonNullValues)
			col.PIIType = det.PIIType
			col.PIIPolicy = det.Policy
		}
		prof.PIIType = col.PIIType
		prof.PIIPolicy = col.PIIPolicy
		effPolicy := effectiveColumnPIIPolicy(col)

		if len(nonNullValues) == 0 {
			if effPolicy == types.OntologyPIIPolicyBlock || effPolicy == types.OntologyPIIPolicyMask {
				col.SampleValues = nil
				col.DistinctValues = nil
			}
			nullSampleCols = append(nullSampleCols, colName)
			continue
		}

		keys, distinctCount, topSamples := computeValueStats(nonNullValues, DefaultSampleTopN)
		prof.DistinctCount = distinctCount

		ratio := float64(distinctCount) / float64(len(keys))
		isUnique := ratio >= UniqueRatioThreshold
		prof.DistinctRatio = &ratio
		prof.IsUnique = &isUnique

		col.DistinctRatio = &ratio
		col.IsUnique = &isUnique

		// 日期格式推断（覆盖日期时间列、文本列以及日期命名的整数列如 YYYYMMDD）
		dateFmt := ""
		if IsDateType(col.DataType) || isTextSampleType(col.DataType) ||
			(isIntegerType(col.DataType) && hasDateLikeColumnName(col.Name)) {
			dateFmt = InferDateFormatForType(col.DataType, nonNullValues)
		}
		prof.Format = dateFmt
		col.Format = dateFmt

		// PII 样本清洗：block 列禁止落库任何样本或唯一值；mask 列仅保存掩码样本且不落库 distinct_values。
		if effPolicy == types.OntologyPIIPolicyBlock {
			prof.SampleValues = nil
			prof.DistinctValues = nil
			col.SampleValues = nil
			col.DistinctValues = nil
			continue
		}

		// 日期列、UUID 列或识别出日期格式的列不将样本值混入 sample_values 枚举展示
		if !isExcludedSampleType(col.DataType) && dateFmt == "" {
			samples := collectColumnSampleValues(ctx, conn, schemaName, table.Name, col, distinctCount, isUnique, topSamples, nonNullValues, lowCardMax, probeDistinct)
			if effPolicy == types.OntologyPIIPolicyMask {
				maskType := strings.TrimSpace(col.PIIType)
				if maskType == "" {
					maskType = types.OntologyPIITypeCustom
				}
				samples = pii.MaskSampleValues(maskType, samples)
				col.DistinctValues = nil
			}
			if len(samples) > 0 {
				prof.SampleValues = samples
				col.SampleValues = encodeJSONArray(samples)
			} else {
				col.SampleValues = nil
			}
		} else {
			col.SampleValues = nil
		}
		if effPolicy == types.OntologyPIIPolicyMask {
			prof.DistinctValues = nil
			col.DistinctValues = nil
		}
	}

	// 样本中全 NULL 的列，按每 500 列合并为一条 COUNT(col) 查询确认是否整表全空
	allNullSet := make(map[string]struct{})
	if len(nullSampleCols) > 0 {
		for start := 0; start < len(nullSampleCols); start += ProfileCountNullBatchSize {
			end := start + ProfileCountNullBatchSize
			if end > len(nullSampleCols) {
				end = len(nullSampleCols)
			}
			batch := nullSampleCols[start:end]
			counts, countErr := conn.CountNonNullBatch(ctx, schemaName, table.Name, batch)
			if countErr != nil {
				logger.Warnf(ctx, "[OntologyProfile] count non-null batch failed for %s.%s: %v", schemaName, table.Name, countErr)
				continue
			}
			for _, colName := range batch {
				if counts[colName] == 0 {
					allNullSet[colName] = struct{}{}
					prof := result.Profiles[colName]
					col := colByName[colName]
					prof.AllNull = true
					prof.IsUnique = nil
					prof.DistinctRatio = nil
					prof.Format = ""
					prof.SampleValues = nil
					prof.DistinctValues = nil

					col.IsUnique = nil
					col.DistinctRatio = nil
					col.Format = ""
					col.SampleValues = nil
					col.DistinctValues = nil
					result.AllNullColumns = append(result.AllNullColumns, colName)
				}
			}
		}
	}

	// 为疑似外键或主键列采集底部有序唯一值（distinct_values），供 Stage 3 语义外键对比值域
	keyCandidates := identifyKeyColumns(table, columns, result.Profiles, cfg.KeyColumnNames, allNullSet)
	for _, colName := range keyCandidates {
		vals, probeErr := conn.ProbeDistinctValues(ctx, schemaName, table.Name, colName, keyDistinctLimit, true)
		if probeErr != nil {
			logger.Warnf(ctx, "[OntologyProfile] probe key distinct values failed for %s.%s.%s: %v", schemaName, table.Name, colName, probeErr)
			continue
		}
		if len(vals) == 0 {
			continue
		}
		prof := result.Profiles[colName]
		col := colByName[colName]
		prof.DistinctValues = vals
		col.DistinctValues = encodeJSONArray(vals)
		result.ProbedKeyColumns = append(result.ProbedKeyColumns, colName)
	}

	if cfg.CatalogRepo != nil && cfg.CatalogRepo.IsAvailable() {
		for _, col := range columns {
			if col == nil || strings.TrimSpace(col.ID) == "" || col.TenantID == 0 {
				continue
			}
			prof := result.Profiles[col.Name]
			if prof != nil && prof.SkippedLOB {
				continue
			}
			switch effectiveColumnPIIPolicy(col) {
			case types.OntologyPIIPolicyBlock:
				col.SampleValues = nil
				col.DistinctValues = nil
			case types.OntologyPIIPolicyMask:
				col.DistinctValues = nil
			}
			col.UpdatedAt = now
			if err := cfg.CatalogRepo.UpdateColumnProfile(ctx, col); err != nil {
				return nil, fmt.Errorf("persist profile for column %q: %w", col.Name, err)
			}
		}
	}

	return result, nil
}

func collectColumnSampleValues(
	ctx context.Context,
	conn connector.Connector,
	schemaName, tableName string,
	col *types.OntologyColumn,
	distinctCount int,
	isUnique bool,
	topSamples []any,
	nonNullValues []any,
	lowCardMax int,
	probeDistinct bool,
) []any {
	if isJSONType(col.DataType) {
		return extractJSONTopLevelKeys(nonNullValues, maxJSONKeysSampled)
	}

	selected := filterPersistedSamples(topSamples)

	// 低基数文本/枚举列：调用 ProbeDistinctValues(orderAsc=false) 采集高频完整枚举值，避免首 N 行样本遗漏长尾枚举
	if probeDistinct && !isUnique && distinctCount <= lowCardMax && isTextSampleType(col.DataType) {
		probed, err := conn.ProbeDistinctValues(ctx, schemaName, tableName, col.Name, lowCardMax+1, false)
		if err != nil {
			logger.Warnf(ctx, "[OntologyProfile] probe distinct enum values failed for %s.%s.%s: %v", schemaName, tableName, col.Name, err)
		} else if len(probed) > 0 && len(probed) <= lowCardMax {
			filtered := filterPersistedSamples(probed)
			if len(filtered) > 0 {
				selected = filtered
			}
		}
	}

	if isTextSampleType(col.DataType) {
		shapes := DetectMixedDateShapes(nonNullValues)
		if len(shapes) > 1 {
			selected = append(selected, fmt.Sprintf("[WARNING mixed date formats observed: %s]", strings.Join(shapes, ", ")))
		}
	}
	return selected
}

func extractColumnNonNullValues(rows []map[string]any, colName string) []any {
	out := make([]any, 0, len(rows))
	lowerName := strings.ToLower(colName)
	for _, row := range rows {
		if row == nil {
			continue
		}
		val, ok := row[colName]
		if !ok {
			for k, rv := range row {
				if strings.ToLower(k) == lowerName {
					val = rv
					ok = true
					break
				}
			}
		}
		if !ok || val == nil {
			continue
		}
		out = append(out, val)
	}
	return out
}

func computeValueStats(values []any, topN int) ([]string, int, []any) {
	keys := make([]string, len(values))
	counts := make(map[string]int, len(values))
	firstVal := make(map[string]any, len(values))
	firstPos := make(map[string]int, len(values))

	for i, v := range values {
		k := canonicalSampleKey(v)
		keys[i] = k
		counts[k]++
		if _, exists := firstVal[k]; !exists {
			firstVal[k] = v
			firstPos[k] = i
		}
	}

	uniqueKeys := make([]string, 0, len(counts))
	for k := range counts {
		uniqueKeys = append(uniqueKeys, k)
	}
	sort.Slice(uniqueKeys, func(i, j int) bool {
		ci, cj := counts[uniqueKeys[i]], counts[uniqueKeys[j]]
		if ci != cj {
			return ci > cj
		}
		return firstPos[uniqueKeys[i]] < firstPos[uniqueKeys[j]]
	})

	limit := min(topN, len(uniqueKeys))
	topSamples := make([]any, 0, limit)
	for i := 0; i < limit; i++ {
		topSamples = append(topSamples, firstVal[uniqueKeys[i]])
	}
	return keys, len(counts), topSamples
}

func canonicalSampleKey(v any) string {
	raw, err := json.Marshal(v)
	if err == nil {
		return string(raw)
	}
	return fmt.Sprintf("%T:%v", v, v)
}

func filterPersistedSamples(values []any) []any {
	out := make([]any, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, v := range values {
		if v == nil || !keepPersistedSample(v) {
			continue
		}
		k := canonicalSampleKey(v)
		if _, exists := seen[k]; exists {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, v)
	}
	return out
}

func keepPersistedSample(v any) bool {
	switch tv := v.(type) {
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return true
	case string:
		return utf8.RuneCountInString(tv) <= DefaultMaxSampleValueLen
	default:
		return utf8.RuneCountInString(canonicalSampleKey(v)) <= DefaultMaxSampleValueLen
	}
}

func extractJSONTopLevelKeys(values []any, limit int) []any {
	var keys []any
	seen := make(map[string]struct{})
	for _, v := range values {
		var m map[string]any
		switch tv := v.(type) {
		case map[string]any:
			m = tv
		case string:
			trimmed := strings.TrimSpace(tv)
			if strings.HasPrefix(trimmed, "{") {
				_ = json.Unmarshal([]byte(trimmed), &m)
			}
		case []byte:
			trimmed := strings.TrimSpace(string(tv))
			if strings.HasPrefix(trimmed, "{") {
				_ = json.Unmarshal([]byte(trimmed), &m)
			}
		}
		if len(m) == 0 {
			continue
		}
		kList := make([]string, 0, len(m))
		for k := range m {
			kList = append(kList, k)
		}
		sort.Strings(kList)
		for _, k := range kList {
			if _, exists := seen[k]; !exists {
				seen[k] = struct{}{}
				keys = append(keys, k)
				if len(keys) >= limit {
					return keys
				}
			}
		}
	}
	return keys
}

func identifyKeyColumns(
	table *types.OntologyTable,
	columns []*types.OntologyColumn,
	profiles map[string]*ColumnProfile,
	extraKeyNames []string,
	allNullSet map[string]struct{},
) []string {
	explicitKeys := make(map[string]struct{}, len(table.PK)+len(extraKeyNames))
	for _, pk := range table.PK {
		explicitKeys[strings.ToLower(strings.TrimSpace(pk))] = struct{}{}
	}
	for _, k := range extraKeyNames {
		explicitKeys[strings.ToLower(strings.TrimSpace(k))] = struct{}{}
	}

	var out []string
	for _, col := range columns {
		if col == nil || strings.TrimSpace(col.Name) == "" {
			continue
		}
		if _, isNull := allNullSet[col.Name]; isNull {
			continue
		}
		prof := profiles[col.Name]
		if prof != nil && (prof.SkippedLOB || prof.SampledNonNull == 0) {
			continue
		}
		if isNonKeyType(col.DataType) || (prof != nil && prof.Format != "") {
			continue
		}
		if effPolicy := effectiveColumnPIIPolicy(col); effPolicy == types.OntologyPIIPolicyBlock || effPolicy == types.OntologyPIIPolicyMask {
			continue
		}

		lower := strings.ToLower(col.Name)
		_, isExplicit := explicitKeys[lower]
		isUnique := prof != nil && prof.IsUnique != nil && *prof.IsUnique
		if isExplicit || isUnique || hasKeyLikeColumnName(col.Name) {
			out = append(out, col.Name)
		}
	}
	sort.Strings(out)
	return out
}

func hasKeyLikeColumnName(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "id" ||
		strings.HasSuffix(lower, "_id") ||
		strings.HasSuffix(lower, "_code") ||
		strings.HasSuffix(lower, "_key") ||
		strings.HasSuffix(lower, "_no") ||
		strings.HasSuffix(lower, "_num") {
		return true
	}
	// 兼容驼峰命名如 customerId / orderID
	if len(name) > 2 && strings.HasSuffix(lower, "id") {
		prev := rune(name[len(name)-3])
		cur := rune(name[len(name)-2])
		if unicode.IsLower(prev) && unicode.IsUpper(cur) {
			return true
		}
	}
	return false
}

func isTextSampleType(dataType string) bool {
	return containsAnyToken(dataType, textSampleTypeTokens)
}

func isExcludedSampleType(dataType string) bool {
	return containsAnyToken(dataType, excludedSampleTypeToken)
}

func isJSONType(dataType string) bool {
	return strings.Contains(strings.ToLower(dataType), "json")
}

func isIntegerType(dataType string) bool {
	return containsAnyToken(dataType, intTypeTokens)
}

func isNonKeyType(dataType string) bool {
	return containsAnyToken(dataType, nonKeyTypeTokens)
}

func hasDateLikeColumnName(name string) bool {
	return containsAnyToken(name, dateNameHints)
}

func containsAnyToken(value string, tokens []string) bool {
	lowered := strings.ToLower(strings.TrimSpace(value))
	if lowered == "" {
		return false
	}
	for _, token := range tokens {
		if strings.Contains(lowered, token) {
			return true
		}
	}
	return false
}

func effectiveColumnPIIPolicy(col *types.OntologyColumn) string {
	if col == nil {
		return ""
	}
	policy := strings.TrimSpace(col.PIIPolicy)
	if policy != "" {
		return policy
	}
	piiType := strings.TrimSpace(col.PIIType)
	if piiType == "" {
		return ""
	}
	return types.DefaultPIIPolicyForType(piiType)
}

func encodeJSONArray(values []any) types.JSON {
	if len(values) == 0 {
		return nil
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return nil
	}
	return types.JSON(raw)
}
