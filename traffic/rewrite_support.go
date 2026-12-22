// Ported from BaaRai/ARTEX@95c5cea traffic/rewrite* integration (compact).
package traffic

import (
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/Autumn-27/artex/traffic/rewrite"
	mproxy "github.com/lqqyt2423/go-mitmproxy/proxy"
)

const rewrittenExistsSQL = `EXISTS(SELECT 1 FROM exchange_rewrites r WHERE r.exchange_id=exchanges.id AND r.outcome='applied')`

func rewriteFilterSQL(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "rewritten", "true", "1":
		return rewrittenExistsSQL, true
	case "original", "false", "0":
		return "NOT " + rewrittenExistsSQL, true
	default:
		return "", false
	}
}

func (t *Traffic) SetRewriteRules(s *rewrite.Set) { t.rewriteRules.Store(s) }
func (t *Traffic) RewriteRules() *rewrite.Set     { return t.rewriteRules.Load() }

func (t *Traffic) SetTamperHooks(hs *HookSet) { t.tamperHooks.Store(hs) }
func (t *Traffic) TamperHooks() *HookSet {
	if t == nil {
		return nil
	}
	return t.tamperHooks.Load()
}

func (t *Traffic) RewriteInfo(id string) (bool, []int64, error) {
	rows, err := t.db.Query(`SELECT DISTINCT rule_id FROM exchange_rewrites WHERE exchange_id=? AND outcome='applied' ORDER BY rule_id`, id)
	if err != nil {
		return false, nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var rid sql.NullInt64
		if err := rows.Scan(&rid); err != nil {
			return false, nil, err
		}
		if rid.Valid && rid.Int64 > 0 {
			ids = append(ids, rid.Int64)
		}
	}
	var one int
	err = t.db.QueryRow(`SELECT 1 FROM exchange_rewrites WHERE exchange_id=? AND outcome='applied' LIMIT 1`, id).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, ids, nil
	}
	return err == nil, ids, err
}

func (t *Traffic) RewriteStats() map[string]int {
	total, rewritten := 0, 0
	_ = t.db.QueryRow(`SELECT COUNT(*) FROM exchanges`).Scan(&total)
	_ = t.db.QueryRow(`SELECT COUNT(DISTINCT exchange_id) FROM exchange_rewrites WHERE outcome='applied'`).Scan(&rewritten)
	return map[string]int{"exchanges": total, "rewritten": rewritten}
}

func writeRewriteTraces(tx *sql.Tx, exchangeID string, lines []rewrite.TraceLine) error {
	for i, l := range lines {
		var ruleID, hookID any
		if l.RuleID > 0 {
			ruleID = l.RuleID
		}
		if l.HookID > 0 {
			hookID = l.HookID
		}
		source := l.SourceKind
		if source == "" {
			source = rewrite.SourceKindRule
		}
		var after any
		if len(l.After) > 0 {
			after = l.After
		}
		if _, err := tx.Exec(`INSERT OR REPLACE INTO exchange_rewrites(exchange_id,seq,phase,source_kind,rule_id,hook_id,hook_version,rule_snapshot,action,field,outcome,reason,before_hash,after_hash,after_inline) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			exchangeID, i, string(l.Phase), source, ruleID, hookID, l.HookVersion, nullIfEmptyString(l.RuleSnapshot), nullIfEmptyString(l.Action), nullIfEmptyString(l.Field), l.Outcome, l.Reason, nullIfEmptyString(l.BeforeHash), nullIfEmptyString(l.AfterHash), after); err != nil {
			return err
		}
	}
	return nil
}

func nullIfEmptyString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

type rewriteOriginalRequest struct {
	method string
	url    *url.URL
	header http.Header
	body   []byte
}

func (s *sink) applyRewriteRequest(f *mproxy.Flow) {
	set := s.t.RewriteRules()
	hooks := s.t.TamperHooks()
	if (set == nil && hooks == nil) || f.Request == nil || f.Request.URL == nil {
		return
	}
	if _, exists := s.t.rewriteOriginals.Load(f.Id); !exists {
		u := *f.Request.URL
		s.t.rewriteOriginals.Store(f.Id, rewriteOriginalRequest{method: f.Request.Method, url: &u, header: f.Request.Header.Clone(), body: append([]byte(nil), f.Request.Body...)})
	}
	in := rewrite.Input{Request: rewrite.Request{Method: f.Request.Method, URL: f.Request.URL, Header: f.Request.Header, Body: f.Request.Body}, IsBinary: isBinaryBody}
	var res rewrite.Result
	if set != nil {
		res = set.Apply(rewrite.PhaseRequest, in)
	} else {
		res = rewrite.Result{Request: in.Request, Response: in.Response}
	}
	if hooks != nil {
		hIn := rewrite.Input{Request: res.Request, Response: res.Response, IsBinary: isBinaryBody}
		hRes := hooks.Apply(rewrite.PhaseRequest, hIn, res.Tainted)
		if hRes.Changed {
			res.Changed, res.Request, res.Response = true, hRes.Request, hRes.Response
		}
		res.Lines = append(res.Lines, hRes.Lines...)
	}
	if res.Changed {
		f.Request.Method = res.Request.Method
		if res.Request.URL != nil {
			f.Request.URL = res.Request.URL
		}
		f.Request.Header = res.Request.Header
		f.Request.Body = res.Request.Body
	}
	if len(res.Lines) > 0 {
		s.t.rewriteTraces.Store(f.Id, res.Lines)
	}
}

func (s *sink) applyRewriteResponse(f *mproxy.Flow) {
	set := s.t.RewriteRules()
	hooks := s.t.TamperHooks()
	if (set == nil && hooks == nil) || f.Request == nil || f.Response == nil {
		return
	}
	in := rewrite.Input{
		Request:  rewrite.Request{Method: f.Request.Method, URL: f.Request.URL, Header: f.Request.Header, Body: f.Request.Body},
		Response: rewrite.Response{Status: f.Response.StatusCode, Header: f.Response.Header, Body: f.Response.Body},
		IsBinary: isBinaryBody,
	}
	var res rewrite.Result
	if set != nil {
		res = set.Apply(rewrite.PhaseResponse, in)
	} else {
		res = rewrite.Result{Request: in.Request, Response: in.Response}
	}
	if hooks != nil {
		hIn := rewrite.Input{Request: res.Request, Response: res.Response, IsBinary: isBinaryBody}
		hRes := hooks.Apply(rewrite.PhaseResponse, hIn, res.Tainted)
		if hRes.Changed {
			res.Changed, res.Request, res.Response = true, hRes.Request, hRes.Response
		}
		res.Lines = append(res.Lines, hRes.Lines...)
	}
	if res.Changed {
		f.Response.StatusCode = res.Response.Status
		f.Response.Header = res.Response.Header
		f.Response.Body = res.Response.Body
	}
	if len(res.Lines) > 0 {
		if prev, ok := s.t.rewriteTraces.Load(f.Id); ok {
			if old, ok2 := prev.([]rewrite.TraceLine); ok2 {
				s.t.rewriteTraces.Store(f.Id, append(old, res.Lines...))
				return
			}
		}
		s.t.rewriteTraces.Store(f.Id, res.Lines)
	}
}

// replayNonceHeader is the internal replay header.
const replayNonceHeader = "X-ARTEX-Replay-Nonce"
