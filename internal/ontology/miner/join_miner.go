package miner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"

	"github.com/Tencent/WeKnora/internal/ontology/sqlguard"
	"github.com/Tencent/WeKnora/internal/types"
)

func unorderedColumnPairKey(idA, idB string) string {
	if idA > idB {
		idA, idB = idB, idA
	}
	return idA + "\x00" + idB
}

func semanticFKFingerprint(colIDA, colIDB string) string {
	if colIDA > colIDB {
		colIDA, colIDB = colIDB, colIDA
	}
	sum := sha256.Sum256([]byte("semantic_fk:" + colIDA + ":" + colIDB))
	return hex.EncodeToString(sum[:])
}

func mineJoinCandidates(
	ctx context.Context,
	items []parsedHistoryItem,
	idx *catalogIndex,
	declaredFKs []*types.OntologyForeignKey,
	existingSemanticFKs []*types.OntologySemanticFK,
	maxCandidates int,
	verifier JoinVerifyFunc,
) []MinedFKCandidate {
	existing := make(map[string]struct{}, len(declaredFKs)+len(existingSemanticFKs))
	for _, fk := range declaredFKs {
		if fk != nil && fk.SourceColumnID != "" && fk.TargetColumnID != "" {
			existing[unorderedColumnPairKey(fk.SourceColumnID, fk.TargetColumnID)] = struct{}{}
		}
	}
	for _, fk := range existingSemanticFKs {
		// 包含 declared / inferred / manual 以及 is_rejected=true 的列对，确保人工拒绝的候选不再重复挖掘。
		if fk != nil && fk.SourceColumnID != "" && fk.TargetColumnID != "" {
			existing[unorderedColumnPairKey(fk.SourceColumnID, fk.TargetColumnID)] = struct{}{}
		}
	}

	type aggEntry struct {
		cand      MinedFKCandidate
		bestCount int
	}
	agg := make(map[string]*aggEntry)

	recordPair := func(
		tblA *types.OntologyTable, colA *types.OntologyColumn,
		tblB *types.OntologyTable, colB *types.OntologyColumn,
		item parsedHistoryItem,
	) {
		if tblA == nil || colA == nil || tblB == nil || colB == nil {
			return
		}
		if tblA.ID == tblB.ID {
			return // 忽略自连接
		}
		if _, exists := existing[unorderedColumnPairKey(colA.ID, colB.ID)]; exists {
			return
		}
		if idx.shareTermFamily(tblA.ID, tblB.ID) {
			return // 忽略同构表族内分表之间的配对
		}

		// 规范方向：优先非主键 -> 主键；否则按 schema.table.column 字典序保持稳定。
		srcTbl, srcCol, tgtTbl, tgtCol := tblA, colA, tblB, colB
		aIsPK := idx.isPrimaryKeyColumn(tblA, colA.Name)
		bIsPK := idx.isPrimaryKeyColumn(tblB, colB.Name)
		if aIsPK && !bIsPK {
			srcTbl, srcCol, tgtTbl, tgtCol = tblB, colB, tblA, colA
		} else if aIsPK == bIsPK {
			leftKey := strings.ToLower(idx.schemaByID[tblA.SchemaID] + "." + tblA.Name + "." + colA.Name)
			rightKey := strings.ToLower(idx.schemaByID[tblB.SchemaID] + "." + tblB.Name + "." + colB.Name)
			if leftKey > rightKey {
				srcTbl, srcCol, tgtTbl, tgtCol = tblB, colB, tblA, colA
			}
		}

		fp := semanticFKFingerprint(srcCol.ID, tgtCol.ID)
		entry, ok := agg[fp]
		if !ok {
			agg[fp] = &aggEntry{
				cand: MinedFKCandidate{
					Fingerprint:       fp,
					SourceColumnID:    srcCol.ID,
					SourceSchema:      idx.schemaByID[srcTbl.SchemaID],
					SourceTable:       srcTbl.Name,
					SourceColumn:      srcCol.Name,
					TargetColumnID:    tgtCol.ID,
					TargetSchema:      idx.schemaByID[tgtTbl.SchemaID],
					TargetTable:       tgtTbl.Name,
					TargetColumn:      tgtCol.Name,
					Frequency:         item.count,
					SampleSQLRedacted: item.redactedSQL,
				},
				bestCount: item.count,
			}
			return
		}
		entry.cand.Frequency += item.count
		if item.count > entry.bestCount {
			entry.bestCount = item.count
			entry.cand.SampleSQLRedacted = item.redactedSQL
		}
	}

	for _, item := range items {
		seenInQuery := make(map[string]struct{})
		emit := func(tblA *types.OntologyTable, colA *types.OntologyColumn, tblB *types.OntologyTable, colB *types.OntologyColumn) {
			if tblA == nil || colA == nil || tblB == nil || colB == nil || tblA.ID == tblB.ID {
				return
			}
			fp := semanticFKFingerprint(colA.ID, colB.ID)
			if _, dup := seenInQuery[fp]; dup {
				return
			}
			seenInQuery[fp] = struct{}{}
			recordPair(tblA, colA, tblB, colB, item)
		}

		for _, scope := range item.query.AllScopes() {
			byAlias, physical := idx.buildScopeSources(scope)
			if len(physical) < 2 {
				continue
			}

			// 1. 显式 JOIN ON / USING
			leftTables := make([]*types.OntologyTable, 0, len(scope.FromTables)+len(scope.Joins))
			for _, ft := range scope.FromTables {
				if tbl := idx.resolveTable(ft); tbl != nil {
					leftTables = append(leftTables, tbl)
				}
			}
			for _, jc := range scope.Joins {
				for _, pred := range jc.OnPredicates {
					if pred.Op != sqlguard.OpEq || pred.Negated || pred.LeftColumn == nil || pred.RightColumn == nil {
						continue
					}
					tblL, colL := idx.resolveScopeColumn(*pred.LeftColumn, byAlias, physical)
					tblR, colR := idx.resolveScopeColumn(*pred.RightColumn, byAlias, physical)
					emit(tblL, colL, tblR, colR)
				}
				rightTbl := idx.resolveTable(jc.Right)
				if rightTbl != nil && len(jc.UsingColumns) > 0 {
					for _, uCol := range jc.UsingColumns {
						colR := idx.resolveColumn(rightTbl, uCol)
						if colR == nil {
							continue
						}
						for _, leftTbl := range leftTables {
							if leftTbl.ID == rightTbl.ID {
								continue
							}
							if colL := idx.resolveColumn(leftTbl, uCol); colL != nil {
								emit(leftTbl, colL, rightTbl, colR)
							}
						}
					}
				}
				if rightTbl != nil {
					leftTables = append(leftTables, rightTbl)
				}
			}

			// 2. 兼容逗号连接（FROM a, b WHERE a.k = b.k）与 MySQL CrossJoin 形态的隐式等值 Join
			if len(scope.FromTables) >= 2 || hasCrossJoinWithoutOn(scope.Joins) {
				for _, pred := range scope.WherePredicates {
					if pred.Op != sqlguard.OpEq || pred.Negated || pred.LeftColumn == nil || pred.RightColumn == nil {
						continue
					}
					tblL, colL := idx.resolveScopeColumn(*pred.LeftColumn, byAlias, physical)
					tblR, colR := idx.resolveScopeColumn(*pred.RightColumn, byAlias, physical)
					emit(tblL, colL, tblR, colR)
				}
			}
		}
	}

	out := make([]MinedFKCandidate, 0, len(agg))
	for _, entry := range agg {
		out = append(out, entry.cand)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Frequency != out[j].Frequency {
			return out[i].Frequency > out[j].Frequency
		}
		return out[i].Fingerprint < out[j].Fingerprint
	})
	if maxCandidates > 0 && len(out) > maxCandidates {
		out = out[:maxCandidates]
	}

	if verifier != nil {
		for i := range out {
			c := &out[i]
			matched, err := verifier(ctx, c.SourceSchema, c.SourceTable, c.SourceColumn, c.TargetSchema, c.TargetTable, c.TargetColumn)
			if err != nil {
				c.IsDataBacked = false
				c.Verified = false
				continue
			}
			c.IsDataBacked = matched
			c.Verified = true
		}
	}

	return out
}

// FormatFKDescription 生成候选外键的人类可读说明（供服务层日志或 UI 摘要展示）。
func FormatFKDescription(c MinedFKCandidate) string {
	return fmt.Sprintf("%s.%s -> %s.%s", c.SourceTable, c.SourceColumn, c.TargetTable, c.TargetColumn)
}

func hasCrossJoinWithoutOn(joins []sqlguard.JoinClause) bool {
	for _, jc := range joins {
		if jc.JoinType == sqlguard.JoinCross && len(jc.OnPredicates) == 0 && len(jc.UsingColumns) == 0 {
			return true
		}
	}
	return false
}
