// B9（判断融合）确定性分桶的单元断言：桶划分稳定、同 root_cause_key 在合并阶段并组。
package server

import (
	"testing"

	"github.com/Autumn-27/artex/db"
)

func b9Finding(id int64, vulnClass string, assets ...int64) *db.DBFinding {
	return &db.DBFinding{ID: id, VulnClass: vulnClass, AssetIDs: assets}
}

func TestSplitFindingMergeBucketsIsDeterministicAndBounded(t *testing.T) {
	findings := make([]*db.DBFinding, 0, 30)
	for i := int64(1); i <= 30; i++ {
		findings = append(findings, b9Finding(i, "sqli"))
	}
	buckets := splitFindingMergeBuckets(findings)
	if len(buckets) != 2 {
		t.Fatalf("30 条同类型候选应切成 2 个桶, got %d", len(buckets))
	}
	if len(buckets[0]) != findingMergeBucketLimit || len(buckets[1]) != 30-findingMergeBucketLimit {
		t.Fatalf("桶大小不符: %d/%d", len(buckets[0]), len(buckets[1]))
	}
	// 同一输入重复调用必须给出同样的划分（分桶是确定性的，不受 map 迭代顺序影响）。
	again := splitFindingMergeBuckets(findings)
	if len(again) != len(buckets) {
		t.Fatalf("重复调用划分不一致: %d vs %d", len(again), len(buckets))
	}
	for i := range buckets {
		for j := range buckets[i] {
			if buckets[i][j].ID != again[i][j].ID {
				t.Fatalf("桶 %d 顺序不稳定 at %d", i, j)
			}
		}
	}
}

func TestSplitFindingMergeBucketsSeparatesDistinctKeys(t *testing.T) {
	buckets := splitFindingMergeBuckets([]*db.DBFinding{
		b9Finding(1, "sqli", 10),
		b9Finding(2, "sqli", 10),
		b9Finding(3, "sqli", 11),
		b9Finding(4, "xss"),
		b9Finding(5, ""),
	})
	if len(buckets) != 4 {
		t.Fatalf("不同类型/资产应各自成桶, got %d", len(buckets))
	}
	// 同键（sqli+资产10）的两条必须在同一桶里。
	var together bool
	for _, bucket := range buckets {
		count := 0
		for _, f := range bucket {
			if f.ID == 1 || f.ID == 2 {
				count++
			}
		}
		if count == 2 {
			together = true
		}
	}
	if !together {
		t.Fatal("同键候选被拆到了不同桶")
	}
}

func TestMergeFindingMergePlansUnifiesSameRootCauseKey(t *testing.T) {
	plans := []findingMergeClusterPlan{
		{Groups: []findingMergeCluster{{FindingIDs: []int64{1, 2}, RootCauseKey: "k1"}}, UngroupedFindingIDs: []int64{9}},
		{Groups: []findingMergeCluster{{FindingIDs: []int64{3}, RootCauseKey: "k1"}, {FindingIDs: []int64{4, 5}, RootCauseKey: "k2"}}, UngroupedFindingIDs: []int64{9, 8}},
	}
	merged := mergeFindingMergePlans(plans)
	if len(merged.Groups) != 2 {
		t.Fatalf("同 root_cause_key 必须并组, groups=%+v", merged.Groups)
	}
	if merged.Groups[0].RootCauseKey != "k1" || len(merged.Groups[0].FindingIDs) != 3 {
		t.Fatalf("并组结果不符: %+v", merged.Groups[0])
	}
	if len(merged.UngroupedFindingIDs) != 2 {
		t.Fatalf("未归并集合应去重求并集: %+v", merged.UngroupedFindingIDs)
	}
}
