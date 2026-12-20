// Ported from IcebergN2026/artex-ld@f89a374 db/exploration.go（BuildEdgesFromFact 的 store 包装，B5）
package db

// BuildEdgesFromFact exposes the DB-level fact→edge derivation on the store so
// the agent tool layer can derive topology edges right after a fact is written.
func (s *ExplorationStore) BuildEdgesFromFact(taskID, factID int64, payload map[string]any, actor string) {
	s.db.BuildEdgesFromFact(taskID, factID, payload, actor)
}
