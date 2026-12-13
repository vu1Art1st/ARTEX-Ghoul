// Ported from RuoJi6/ARTEX@c556195 server/server.go (parseListPageParams and the
// task-list sort helpers). 本仓库的分页是「参数驱动」：不带 page/limit/offset 时
// 仍返回全量（保持既有前端行为），带参数时才分页并附 total/page/page_size/has_more。
package server

import (
	"net/url"
	"strconv"
	"strings"
)

const (
	defaultListPageSize = 50
	maxListPageSize     = 200
)

// listPageRequested reports whether the caller asked for pagination at all.
func listPageRequested(q url.Values) bool {
	for _, key := range []string{"page", "limit", "offset", "size"} {
		if strings.TrimSpace(q.Get(key)) != "" {
			return true
		}
	}
	return false
}

func parseListPageParams(q url.Values, defaultLimit, maxLimit int) (page, limit, offset int) {
	if defaultLimit <= 0 {
		defaultLimit = defaultListPageSize
	}
	if maxLimit <= 0 {
		maxLimit = maxListPageSize
	}
	rawLimit := strings.TrimSpace(q.Get("limit"))
	if rawLimit == "" {
		rawLimit = strings.TrimSpace(q.Get("size"))
	}
	limit = atoiDefault(rawLimit, defaultLimit)
	if limit <= 0 {
		limit = defaultLimit
	} else if limit > maxLimit {
		limit = maxLimit
	}
	if rawOff := strings.TrimSpace(q.Get("offset")); rawOff != "" && strings.TrimSpace(q.Get("page")) == "" {
		offset = atoiDefault(rawOff, 0)
		if offset < 0 {
			offset = 0
		}
		page = (offset / limit) + 1
		return page, limit, offset
	}
	page = atoiDefault(strings.TrimSpace(q.Get("page")), 1)
	if page < 1 {
		page = 1
	}
	offset = (page - 1) * limit
	return page, limit, offset
}

var taskStatusSortRank = map[string]int{
	"created": 0,
	"queued":  1,
	"running": 2,
	"paused":  3,
	"done":    4,
	"failed":  5,
	"timeout": 6,
}

func compareTaskIDStrings(a, b string) int {
	ai, aErr := strconv.ParseInt(a, 10, 64)
	bi, bErr := strconv.ParseInt(b, 10, 64)
	if aErr == nil && bErr == nil {
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
		return 0
	}
	return strings.Compare(a, b)
}
