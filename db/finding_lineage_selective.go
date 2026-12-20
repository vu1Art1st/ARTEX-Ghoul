// Ported from IcebergN2026/artex-ld@f89a374 db/exploration.go（queryFindingLineage 的 selective 分支，B4）
// 说明：本仓库既有 FindingLineage 只提供全边版本；证据子图复制需要只沿 yields/derived_from
// 且只含 intent/fact/finding 的选择性血缘，故把源 selective 分支独立移植。
package db

import (
	"database/sql"
	"time"
)

type findingLineageQuerier interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

type findingLineageEdge struct {
	Edge
	CreatedAt time.Time
}

// queryFindingLineageSelective 读取只沿 yields/derived_from、只含 intent/fact/finding 的祖先链。
func queryFindingLineageSelective(q findingLineageQuerier, explorationID, nodeID int64) ([]*Node, []findingLineageEdge, error) {
	const relationFilter = " AND e.rel IN ('yields','derived_from')"
	const sourceNodeJoin = `JOIN exploration_nodes source_node
      ON source_node.id=e.src_id AND source_node.exploration_id=e.exploration_id
     AND source_node.kind IN ('intent','fact','finding')`
	const nodeKindFilter = " AND kind IN ('intent','fact','finding')"
	// anc = the node itself + everything that can reach it via edges (walk src<-dst).
	nodeRows, err := q.Query(`
WITH RECURSIVE anc(id) AS (
    SELECT $2::bigint
  UNION
    SELECT e.src_id
    FROM exploration_edges e
    JOIN anc ON e.dst_id = anc.id
    `+sourceNodeJoin+`
    WHERE e.exploration_id = $1`+relationFilter+`
)
SELECT `+nodeCols+`
FROM exploration_nodes
WHERE exploration_id = $1 AND id IN (SELECT id FROM anc)`+nodeKindFilter+`
ORDER BY id`, explorationID, nodeID)
	if err != nil {
		return nil, nil, err
	}
	defer nodeRows.Close()
	nodes, err := scanNodes(nodeRows)
	if err != nil {
		return nil, nil, err
	}
	if len(nodes) == 0 {
		return nil, nil, nil
	}
	// Edges among the ancestor set only (the lineage's internal relations).
	edgeRows, err := q.Query(`
WITH RECURSIVE anc(id) AS (
    SELECT $2::bigint
  UNION
    SELECT e.src_id
    FROM exploration_edges e
    JOIN anc ON e.dst_id = anc.id
    `+sourceNodeJoin+`
    WHERE e.exploration_id = $1`+relationFilter+`
)
SELECT e.src_id, e.rel, e.dst_id, e.created_at
FROM exploration_edges e
WHERE e.exploration_id = $1
  AND e.src_id IN (SELECT id FROM anc)
  AND e.dst_id IN (SELECT id FROM anc)`+relationFilter+`
ORDER BY e.src_id, e.rel, e.dst_id`, explorationID, nodeID)
	if err != nil {
		return nil, nil, err
	}
	defer edgeRows.Close()
	var edges []findingLineageEdge
	for edgeRows.Next() {
		var edge findingLineageEdge
		if err := edgeRows.Scan(&edge.From, &edge.Rel, &edge.To, &edge.CreatedAt); err != nil {
			return nil, nil, err
		}
		edges = append(edges, edge)
	}
	return nodes, edges, edgeRows.Err()
}
