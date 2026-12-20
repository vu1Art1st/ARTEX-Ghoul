// Ported from IcebergN2026/artex-ld@f89a374 db/credentials_test.go / db/host_assets_test.go（B7，节选）
// 适配：本仓库测试基建为 db 包 testDSN(t)；聚焦凭据关系与主机/指纹。
package db

import (
	"strings"
	"testing"
)

func TestCredentialRelationsAndHostAssets(t *testing.T) {
	d, err := Open(testDSN(t))
	if err != nil {
		t.Skipf("postgres unavailable (%v) — skipping", err)
	}
	defer d.Close()
	as := d.Assets()

	task, err := d.CreateTaskWithOptions("B7 凭据测试", "goal", TaskCreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Exec(`DELETE FROM tasks WHERE id=$1`, task.ID)
	defer d.Exec(`DELETE FROM explorations WHERE id=$1`, task.ExplorationID)

	const ip1, ip2 = "10.199.7.1", "10.199.7.2"
	defer d.Exec(`DELETE FROM assets WHERE ip IN ($1,$2)`, ip1, ip2)
	defer d.Exec(`DELETE FROM asset_credentials WHERE username=$1`, "b7user")

	// 服务指纹：后到的带指纹端口不应被旧裸端口顶掉。
	id1, err := as.UpsertIP(UpsertIPReq{IP: ip1, TaskID: task.ID, OpenPorts: []PortService{{Port: 445, Service: "smb"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := as.UpsertIP(UpsertIPReq{IP: ip1, TaskID: task.ID, OpenPorts: []PortService{{Port: 445, Product: "Samba", Version: "4.1"}}}); err != nil {
		t.Fatal(err)
	}
	var portsText string
	if err := d.QueryRow(`SELECT open_ports::text FROM assets WHERE id=$1`, id1).Scan(&portsText); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(portsText, "Samba") || !strings.Contains(portsText, "4.1") {
		t.Fatalf("fingerprint not merged: %s", portsText)
	}
	// 主机投影：按任务过滤 + 内外网三态。
	hosts, total, err := as.QueryHosts(AssetHostFilter{TaskID: task.ID, Limit: 10})
	if err != nil || total != 1 || len(hosts) != 1 || hosts[0].IP != ip1 {
		t.Fatalf("QueryHosts = %+v total=%d err=%v", hosts, total, err)
	}
	inner := true
	if hosts, _, err := as.QueryHosts(AssetHostFilter{TaskID: task.ID, Intranet: &inner, Limit: 10}); err != nil || len(hosts) != 1 {
		t.Fatalf("QueryHosts intranet=true = %v err=%v", hosts, err)
	}
	outer := false
	if hosts, _, err := as.QueryHosts(AssetHostFilter{TaskID: task.ID, Intranet: &outer, Limit: 10}); err != nil || len(hosts) != 0 {
		t.Fatalf("QueryHosts intranet=false = %v err=%v", hosts, err)
	}

	// 凭据身份 + 关系：同身份去重、跨资产认证成功。
	id2, err := as.UpsertIP(UpsertIPReq{IP: ip2, TaskID: task.ID, OpenPorts: []PortService{{Port: 22, Service: "ssh"}}})
	if err != nil {
		t.Fatal(err)
	}
	credID, err := as.Credentials().UpsertDiscovered(AssetCredentialInput{CredType: "password", Username: "b7user", Secret: "pw"}, AssetCredentialLinkInput{AssetID: id1, Relation: CredentialRelationDiscovered, Target: "smb", Source: "config"})
	if err != nil {
		t.Fatalf("UpsertDiscovered: %v", err)
	}
	credID2, err := as.Credentials().UpsertDiscovered(AssetCredentialInput{CredType: "password", Username: "b7user", Secret: "pw"}, AssetCredentialLinkInput{AssetID: id2, Relation: CredentialRelationDiscovered, Target: "ssh", Source: "config"})
	if err != nil || credID2 != credID {
		t.Fatalf("same identity should dedup: %d vs %d, err=%v", credID2, credID, err)
	}
	if err := as.Credentials().MarkVerified(credID, id2, "ssh", "login ok"); err != nil {
		t.Fatalf("MarkVerified: %v", err)
	}
	auth, err := as.Credentials().AggregateAuth([]int64{id1, id2})
	if err != nil {
		t.Fatal(err)
	}
	// 投影含发现/认证关系；id2 上应同时有 discovered 与 verified。
	if len(auth[id1]) < 1 || len(auth[id2]) < 2 {
		t.Fatalf("AggregateAuth = %+v", auth)
	}
	// 清理资产后孤儿凭据可被回收。
	if _, err := d.Exec(`DELETE FROM assets WHERE ip IN ($1,$2)`, ip1, ip2); err != nil {
		t.Fatal(err)
	}
	if _, err := as.Credentials().PruneOrphaned(); err != nil {
		t.Fatalf("PruneOrphaned: %v", err)
	}
}
