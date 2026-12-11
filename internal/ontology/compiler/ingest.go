package compiler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/models/embedding"
	"github.com/Tencent/WeKnora/internal/ontology/connector"
	"github.com/Tencent/WeKnora/internal/ontology/vector"
	"github.com/Tencent/WeKnora/internal/types"
	"github.com/Tencent/WeKnora/internal/types/interfaces"
	"github.com/google/uuid"
)

const (
	// DefaultEmbedBatchSize 是 Stage 1 物理目录向量化的默认批大小。
	DefaultEmbedBatchSize = 64
	maxSampleValuesInText = 5
)

// ErrEmbeddingModelRequired 表示已启用向量存储但数据源未配置有效的 embedding_model_id。
var ErrEmbeddingModelRequired = errors.New("embedding_model_id is required for ontology catalog vectorization")

// EmbeddingModelLoader 抽象嵌入模型加载能力，默认由 interfaces.ModelService 满足。
type EmbeddingModelLoader interface {
	GetEmbeddingModel(ctx context.Context, modelID string) (embedding.Embedder, error)
}

// IngestConfig 定义 Stage 1 Catalog 差分入库与物理向量化所需的依赖与选项。
type IngestConfig struct {
	CatalogRepo    interfaces.OntologyCatalogRepository
	VectorStore    vector.Store
	ModelLoader    EmbeddingModelLoader
	EmbedBatchSize int
	Now            func() time.Time
}

// IngestResult 汇总 Stage 1 同步后的完整物理目录与统计信息。
type IngestResult struct {
	Schemas           []*types.OntologySchema     `json:"schemas"`
	Tables            []*types.OntologyTable      `json:"tables"`
	Columns           []*types.OntologyColumn     `json:"columns"`
	ForeignKeys       []*types.OntologyForeignKey `json:"foreign_keys"`
	SchemaCount       int                         `json:"schema_count"`
	TableCount        int                         `json:"table_count"`
	ColumnCount       int                         `json:"column_count"`
	ForeignKeyCount   int                         `json:"foreign_key_count"`
	EmbeddingsWritten int                         `json:"embeddings_written"`
}

// IngestCatalog 执行 Stage 1：从外部业务库抽样元数据快照，差分持久化 Schema/Table/Column/FK，
// 保留 description_certified = true 的人工描述并清理已删除对象，随后批量生成 table 与 column 向量。
func IngestCatalog(
	ctx context.Context,
	conn connector.Connector,
	db *types.OntologyDatabase,
	cfg IngestConfig,
) (*IngestResult, error) {
	if conn == nil {
		return nil, errors.New("ontology ingest: connector is required")
	}
	if db == nil || db.TenantID == 0 || strings.TrimSpace(db.ID) == "" {
		return nil, errors.New("ontology ingest: valid database with tenant_id and id is required")
	}
	if cfg.CatalogRepo == nil || !cfg.CatalogRepo.IsAvailable() {
		return nil, types.ErrOntologyUnavailable
	}

	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	syncStartedAt := nowFn().UTC()

	snapshot, err := conn.ExtractCatalog(ctx, []string(db.SchemaWhitelist))
	if err != nil {
		return nil, fmt.Errorf("extract remote catalog: %w", err)
	}
	if snapshot == nil {
		snapshot = &connector.CatalogSnapshot{}
	}

	existingSchemas, err := cfg.CatalogRepo.ListSchemas(ctx, db.TenantID, db.ID)
	if err != nil {
		return nil, fmt.Errorf("list existing schemas: %w", err)
	}
	existingTables, err := cfg.CatalogRepo.ListTables(ctx, db.TenantID, db.ID)
	if err != nil {
		return nil, fmt.Errorf("list existing tables: %w", err)
	}
	existingColumns, err := cfg.CatalogRepo.ListColumnsByDatabase(ctx, db.TenantID, db.ID)
	if err != nil {
		return nil, fmt.Errorf("list existing columns: %w", err)
	}

	existingSchemaByName := make(map[string]*types.OntologySchema, len(existingSchemas))
	for _, s := range existingSchemas {
		if s != nil {
			existingSchemaByName[s.Name] = s
		}
	}
	existingTableByKey := make(map[string]*types.OntologyTable, len(existingTables))
	for _, tbl := range existingTables {
		if tbl != nil {
			existingTableByKey[tbl.SchemaID+"\x00"+tbl.Name] = tbl
		}
	}
	existingColByKey := make(map[string]*types.OntologyColumn, len(existingColumns))
	for _, col := range existingColumns {
		if col != nil {
			existingColByKey[col.TableID+"\x00"+col.Name] = col
		}
	}

	// 1. Upsert schemas（含源表引用但未在 snapshot.Schemas 显式列出的 schema）
	schemaNames := make([]string, 0, len(snapshot.Schemas))
	seenSchemaName := make(map[string]struct{}, len(snapshot.Schemas))
	addSchemaName := func(raw string) {
		name := strings.TrimSpace(raw)
		if name == "" {
			return
		}
		if _, ok := seenSchemaName[name]; ok {
			return
		}
		seenSchemaName[name] = struct{}{}
		schemaNames = append(schemaNames, name)
	}
	for _, s := range snapshot.Schemas {
		addSchemaName(s.Name)
	}
	for _, tbl := range snapshot.Tables {
		addSchemaName(tbl.Schema)
	}

	persistedSchemas := make([]*types.OntologySchema, 0, len(schemaNames))
	schemaByName := make(map[string]*types.OntologySchema, len(schemaNames))
	keepSchemaIDs := make([]string, 0, len(schemaNames))
	for _, name := range schemaNames {
		prev := existingSchemaByName[name]
		schema := &types.OntologySchema{
			ID:         uuid.NewString(),
			TenantID:   db.TenantID,
			DatabaseID: db.ID,
			Name:       name,
			CreatedAt:  syncStartedAt,
			UpdatedAt:  syncStartedAt,
		}
		if prev != nil {
			schema.ID = prev.ID
			schema.Description = prev.Description
			if !prev.CreatedAt.IsZero() {
				schema.CreatedAt = prev.CreatedAt
			}
		}
		if err := cfg.CatalogRepo.UpsertSchema(ctx, schema); err != nil {
			return nil, fmt.Errorf("upsert schema %q: %w", name, err)
		}
		persistedSchemas = append(persistedSchemas, schema)
		schemaByName[name] = schema
		keepSchemaIDs = append(keepSchemaIDs, schema.ID)
	}

	// 2. Upsert tables & columns，并清理被源库删除的列
	persistedTables := make([]*types.OntologyTable, 0, len(snapshot.Tables))
	persistedColumns := make([]*types.OntologyColumn, 0)
	colsByTableID := make(map[string][]*types.OntologyColumn, len(snapshot.Tables))
	schemaNameByTableID := make(map[string]string, len(snapshot.Tables))
	keepTableIDs := make([]string, 0, len(snapshot.Tables))
	keepAllColIDs := make([]string, 0)

	type colLookupKey struct {
		schema string
		table  string
		column string
	}
	colByExact := make(map[colLookupKey]*types.OntologyColumn)
	colByFolded := make(map[colLookupKey][]*types.OntologyColumn)

	for _, tblInfo := range snapshot.Tables {
		schemaName := strings.TrimSpace(tblInfo.Schema)
		tableName := strings.TrimSpace(tblInfo.Name)
		if schemaName == "" || tableName == "" {
			continue
		}
		schemaEntity := schemaByName[schemaName]
		if schemaEntity == nil {
			continue
		}

		tableType := strings.TrimSpace(tblInfo.TableType)
		if tableType == "" {
			tableType = connector.TableTypeBaseTable
		}
		pk := types.OntologyStringList{}
		if len(tblInfo.PrimaryKeys) > 0 {
			pk = types.OntologyStringList(append([]string(nil), tblInfo.PrimaryKeys...))
		}

		prevTable := existingTableByKey[schemaEntity.ID+"\x00"+tableName]
		table := &types.OntologyTable{
			ID:          uuid.NewString(),
			TenantID:    db.TenantID,
			DatabaseID:  db.ID,
			SchemaID:    schemaEntity.ID,
			Name:        tableName,
			TableType:   tableType,
			PK:          pk,
			RowCountEst: tblInfo.RowCountEst,
			CreatedAt:   syncStartedAt,
			UpdatedAt:   syncStartedAt,
		}
		if prevTable != nil {
			table.ID = prevTable.ID
			table.IsJunctionTable = prevTable.IsJunctionTable
			table.Description = prevTable.Description
			table.DescriptionCertified = prevTable.DescriptionCertified
			if !prevTable.CreatedAt.IsZero() {
				table.CreatedAt = prevTable.CreatedAt
			}
		}

		if err := cfg.CatalogRepo.UpsertTable(ctx, table); err != nil {
			return nil, fmt.Errorf("upsert table %q.%q: %w", schemaName, tableName, err)
		}
		persistedTables = append(persistedTables, table)
		keepTableIDs = append(keepTableIDs, table.ID)
		schemaNameByTableID[table.ID] = schemaName

		keepColIDsForTable := make([]string, 0, len(tblInfo.Columns))
		tableCols := make([]*types.OntologyColumn, 0, len(tblInfo.Columns))
		for _, colInfo := range tblInfo.Columns {
			colName := strings.TrimSpace(colInfo.Name)
			if colName == "" {
				continue
			}
			prevCol := existingColByKey[table.ID+"\x00"+colName]
			col := &types.OntologyColumn{
				ID:              uuid.NewString(),
				TenantID:        db.TenantID,
				DatabaseID:      db.ID,
				TableID:         table.ID,
				Name:            colName,
				DataType:        strings.TrimSpace(colInfo.DataType),
				IsNullable:      colInfo.IsNullable,
				OrdinalPosition: colInfo.OrdinalPosition,
				CreatedAt:       syncStartedAt,
				UpdatedAt:       syncStartedAt,
			}
			if prevCol != nil {
				col.ID = prevCol.ID
				col.SampleValues = prevCol.SampleValues
				col.DistinctValues = prevCol.DistinctValues
				col.Format = prevCol.Format
				col.IsUnique = prevCol.IsUnique
				col.DistinctRatio = prevCol.DistinctRatio
				col.IsNotUseful = prevCol.IsNotUseful
				col.Description = prevCol.Description
				col.DescriptionCertified = prevCol.DescriptionCertified
				if !prevCol.CreatedAt.IsZero() {
					col.CreatedAt = prevCol.CreatedAt
				}
			}
			if err := cfg.CatalogRepo.UpsertColumn(ctx, col); err != nil {
				return nil, fmt.Errorf("upsert column %q.%q.%q: %w", schemaName, tableName, colName, err)
			}
			tableCols = append(tableCols, col)
			persistedColumns = append(persistedColumns, col)
			keepColIDsForTable = append(keepColIDsForTable, col.ID)
			keepAllColIDs = append(keepAllColIDs, col.ID)

			exactKey := colLookupKey{schema: schemaName, table: tableName, column: colName}
			colByExact[exactKey] = col
			foldedKey := colLookupKey{
				schema: strings.ToLower(schemaName),
				table:  strings.ToLower(tableName),
				column: strings.ToLower(colName),
			}
			colByFolded[foldedKey] = append(colByFolded[foldedKey], col)
		}
		colsByTableID[table.ID] = tableCols

		if err := cfg.CatalogRepo.DeleteColumnsNotIn(ctx, db.TenantID, table.ID, keepColIDsForTable); err != nil {
			return nil, fmt.Errorf("prune stale columns for table %q: %w", tableName, err)
		}
	}

	resolveCol := func(schema, table, column string) *types.OntologyColumn {
		k := colLookupKey{
			schema: strings.TrimSpace(schema),
			table:  strings.TrimSpace(table),
			column: strings.TrimSpace(column),
		}
		if col := colByExact[k]; col != nil {
			return col
		}
		matches := colByFolded[colLookupKey{
			schema: strings.ToLower(k.schema),
			table:  strings.ToLower(k.table),
			column: strings.ToLower(k.column),
		}]
		if len(matches) == 1 {
			return matches[0]
		}
		return nil
	}

	// 3. Upsert declared FKs 并按 last_seen 清理已消失外键
	persistedFKs := make([]*types.OntologyForeignKey, 0, len(snapshot.ForeignKeys))
	seenFK := make(map[string]struct{}, len(snapshot.ForeignKeys))
	for _, fkInfo := range snapshot.ForeignKeys {
		srcCol := resolveCol(fkInfo.SourceSchema, fkInfo.SourceTable, fkInfo.SourceColumn)
		tgtCol := resolveCol(fkInfo.TargetSchema, fkInfo.TargetTable, fkInfo.TargetColumn)
		if srcCol == nil || tgtCol == nil {
			continue
		}
		pairKey := srcCol.ID + "\x00" + tgtCol.ID
		if _, exists := seenFK[pairKey]; exists {
			continue
		}
		seenFK[pairKey] = struct{}{}

		fk := &types.OntologyForeignKey{
			TenantID:       db.TenantID,
			DatabaseID:     db.ID,
			SourceColumnID: srcCol.ID,
			TargetColumnID: tgtCol.ID,
			LastSeen:       syncStartedAt,
		}
		if err := cfg.CatalogRepo.UpsertForeignKey(ctx, fk); err != nil {
			return nil, fmt.Errorf("upsert foreign key %s -> %s: %w", srcCol.ID, tgtCol.ID, err)
		}
		persistedFKs = append(persistedFKs, fk)
	}

	if err := cfg.CatalogRepo.DeleteStaleForeignKeys(ctx, db.TenantID, db.ID, syncStartedAt); err != nil {
		return nil, fmt.Errorf("prune stale foreign keys: %w", err)
	}

	// 4. 清理源库已删除的表与 Schema
	if err := cfg.CatalogRepo.DeleteTablesNotIn(ctx, db.TenantID, db.ID, keepTableIDs); err != nil {
		return nil, fmt.Errorf("prune stale tables: %w", err)
	}
	if err := cfg.CatalogRepo.DeleteSchemasNotIn(ctx, db.TenantID, db.ID, keepSchemaIDs); err != nil {
		return nil, fmt.Errorf("prune stale schemas: %w", err)
	}

	result := &IngestResult{
		Schemas:         persistedSchemas,
		Tables:          persistedTables,
		Columns:         persistedColumns,
		ForeignKeys:     persistedFKs,
		SchemaCount:     len(persistedSchemas),
		TableCount:      len(persistedTables),
		ColumnCount:     len(persistedColumns),
		ForeignKeyCount: len(persistedFKs),
	}

	// 5. 物理目录批量向量化并写入 pgvector
	if cfg.VectorStore != nil {
		if !cfg.VectorStore.IsAvailable() {
			return nil, types.ErrOntologyUnavailable
		}
		written, err := embedPhysicalCatalog(ctx, db, persistedTables, colsByTableID, schemaNameByTableID, keepTableIDs, keepAllColIDs, cfg)
		if err != nil {
			return nil, err
		}
		result.EmbeddingsWritten = written
	}

	return result, nil
}

type physicalEmbedItem struct {
	objectType string
	objectID   string
	content    string
}

func embedPhysicalCatalog(
	ctx context.Context,
	db *types.OntologyDatabase,
	tables []*types.OntologyTable,
	colsByTableID map[string][]*types.OntologyColumn,
	schemaNameByTableID map[string]string,
	keepTableIDs []string,
	keepAllColIDs []string,
	cfg IngestConfig,
) (int, error) {
	modelID := strings.TrimSpace(db.EmbeddingModelID)
	if modelID == "" {
		return 0, ErrEmbeddingModelRequired
	}
	if cfg.ModelLoader == nil {
		return 0, errors.New("ontology ingest: embedding model loader is required when vector store is enabled")
	}

	items := make([]physicalEmbedItem, 0, len(tables)+len(keepAllColIDs))
	for _, tbl := range tables {
		schemaName := schemaNameByTableID[tbl.ID]
		cols := colsByTableID[tbl.ID]
		items = append(items, physicalEmbedItem{
			objectType: types.OntologyObjectTypeTable,
			objectID:   tbl.ID,
			content:    BuildTableEmbeddingText(db.Name, schemaName, tbl, cols),
		})
		for _, col := range cols {
			items = append(items, physicalEmbedItem{
				objectType: types.OntologyObjectTypeColumn,
				objectID:   col.ID,
				content:    BuildColumnEmbeddingText(db.Name, schemaName, tbl.Name, col),
			})
		}
	}

	written := 0
	if len(items) > 0 {
		modelCtx := ctx
		if _, ok := modelCtx.Value(types.TenantIDContextKey).(uint64); !ok {
			modelCtx = context.WithValue(modelCtx, types.TenantIDContextKey, db.TenantID)
		}
		embedder, err := cfg.ModelLoader.GetEmbeddingModel(modelCtx, modelID)
		if err != nil {
			return 0, fmt.Errorf("load embedding model %q: %w", modelID, err)
		}

		batchSize := cfg.EmbedBatchSize
		if batchSize <= 0 {
			batchSize = DefaultEmbedBatchSize
		}

		for start := 0; start < len(items); start += batchSize {
			end := start + batchSize
			if end > len(items) {
				end = len(items)
			}
			batch := items[start:end]
			texts := make([]string, len(batch))
			for i, it := range batch {
				texts[i] = it.content
			}

			vectors, err := embedder.BatchEmbed(ctx, texts)
			if err != nil {
				return written, fmt.Errorf("batch embed ontology catalog (%d..%d): %w", start, end, err)
			}
			if len(vectors) != len(batch) {
				return written, fmt.Errorf("batch embed returned %d vectors for %d items", len(vectors), len(batch))
			}

			records := make([]vector.Record, 0, len(batch))
			for i, it := range batch {
				if len(vectors[i]) == 0 {
					continue
				}
				records = append(records, vector.Record{
					TenantID:   db.TenantID,
					DatabaseID: db.ID,
					ObjectType: it.objectType,
					ObjectID:   it.objectID,
					Content:    it.content,
					Embedding:  vectors[i],
				})
			}
			if len(records) > 0 {
				if err := cfg.VectorStore.UpsertBatch(ctx, records); err != nil {
					return written, fmt.Errorf("upsert physical catalog embeddings: %w", err)
				}
				written += len(records)
			}
		}
	}

	// 仅在全量向量写入成功后再清理已失效的 table/column 向量，避免中途失败导致召回真空。
	if err := cfg.VectorStore.DeleteByObjectTypeNotIn(ctx, db.TenantID, db.ID, types.OntologyObjectTypeTable, keepTableIDs); err != nil {
		return written, fmt.Errorf("prune stale table embeddings: %w", err)
	}
	if err := cfg.VectorStore.DeleteByObjectTypeNotIn(ctx, db.TenantID, db.ID, types.OntologyObjectTypeColumn, keepAllColIDs); err != nil {
		return written, fmt.Errorf("prune stale column embeddings: %w", err)
	}
	return written, nil
}

// BuildTableEmbeddingText 构造物理表用于向量化的紧凑文本描述（表名 + 列名与类型 + 描述）。
func BuildTableEmbeddingText(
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

// BuildColumnEmbeddingText 构造物理列用于向量化的紧凑文本描述（列名 + 表名 + 类型 + 描述 + 样本值）。
func BuildColumnEmbeddingText(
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
	samples := parseSampleValueStrings(column.SampleValues, maxSampleValuesInText)
	if len(samples) > 0 {
		fmt.Fprintf(&b, ", sample_values: %s", strings.Join(samples, ", "))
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
