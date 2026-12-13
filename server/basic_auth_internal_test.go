// 本仓为 P1（HTTP 身份）补充的用例（非源文件直搬）：
// 覆盖内部路径跳过 Basic Auth 的判定。
package server

import "testing"

// Ported from RuoJi6/ARTEX@c556195 server/basic_auth.go
func TestIsBasicAuthExemptInternalPath(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"/api/internal/policy", true},
		// path.Clean drops the trailing slash, so the bare prefix is not exempt.
		{"/api/internal/", false},
		{"/api/internal/events/ingest", true},
		{"/api/internal/./policy", true},
		// Traversal out of /api/internal must not be exempt.
		{"/api/internal/../tasks", false},
		{"/api/internal/../../etc/passwd", false},
		{"/api/tasks", false},
		{"/api/internal", false},
		{"/API/internal/policy", false},
		{"/api/internalx/policy", false},
		{"/", false},
	}
	for _, tc := range cases {
		if got := isBasicAuthExemptInternalPath(tc.path); got != tc.want {
			t.Errorf("isBasicAuthExemptInternalPath(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}
