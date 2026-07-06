package ops

import (
	"net/url"
	"sort"
	"strings"
	"time"
)

// Scope is the UI state every fragment request carries as query parameters
// (selSymbols, selStrategies, sort, window in the design handoff). The
// server is stateless: scope in, rendered fragment out.
type Scope struct {
	Symbols    []string // multi-select; UNION within the dimension
	Strategies []string // client_ids; multi-select
	WindowKey  string   // 15m | 1h | 4h | today
	SortKey    string   // hb | name | flow
}

// windowDurations maps the selector to a trailing duration. "today" is
// resolved by readers against market open / midnight, so it maps to zero
// here and readers special-case it.
var windowDurations = map[string]time.Duration{
	"15m": 15 * time.Minute,
	"1h":  time.Hour,
	"4h":  4 * time.Hour,
}

// ParseScope reads the canonical query parameters, applying the handoff
// defaults (window 1h, sort by heartbeat).
func ParseScope(q url.Values) Scope {
	s := Scope{
		Symbols:    splitParam(q.Get("symbols")),
		Strategies: splitParam(q.Get("strategies")),
		WindowKey:  q.Get("window"),
		SortKey:    q.Get("sort"),
	}
	if _, ok := windowDurations[s.WindowKey]; !ok && s.WindowKey != "today" {
		s.WindowKey = "1h"
	}
	switch s.SortKey {
	case "hb", "name", "flow":
	default:
		s.SortKey = "hb"
	}
	return s
}

func splitParam(v string) []string {
	if v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := parts[:0]
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Window returns the trailing duration for the scope ("today" → 0, meaning
// "reader resolves it").
func (s Scope) Window() time.Duration {
	return windowDurations[s.WindowKey]
}

// Active reports whether any filter is applied (drives the clear control).
func (s Scope) Active() bool {
	return len(s.Symbols) > 0 || len(s.Strategies) > 0
}

// Matches applies the handoff's filter semantics to one strategy row:
// symbols UNION within (any selected symbol traded matches), strategies
// multi-select, and the two dimensions INTERSECT (a row must pass both).
func (s Scope) Matches(row StrategyRow) bool {
	if len(s.Symbols) > 0 {
		hit := false
		for _, sym := range s.Symbols {
			for _, traded := range row.Symbols {
				if strings.EqualFold(sym, traded) {
					hit = true
					break
				}
			}
			if hit {
				break
			}
		}
		if !hit {
			return false
		}
	}
	if len(s.Strategies) > 0 {
		hit := false
		for _, id := range s.Strategies {
			if id == row.ClientID {
				hit = true
				break
			}
		}
		if !hit {
			return false
		}
	}
	return true
}

// FilterRows returns the rows in scope, sorted by the scope's sort key:
// hb (default) floats sick strategies to the top by descending heartbeat
// age; name is alphabetical; flow is filled+open descending.
func (s Scope) FilterRows(rows []StrategyRow) []StrategyRow {
	out := make([]StrategyRow, 0, len(rows))
	for _, r := range rows {
		if s.Matches(r) {
			out = append(out, r)
		}
	}
	switch s.SortKey {
	case "name":
		sort.Slice(out, func(i, j int) bool { return out[i].Strategy < out[j].Strategy })
	case "flow":
		sort.Slice(out, func(i, j int) bool {
			return out[i].Filled+out[i].Open > out[j].Filled+out[j].Open
		})
	default: // hb
		sort.Slice(out, func(i, j int) bool { return out[i].HeartbeatAge > out[j].HeartbeatAge })
	}
	return out
}

// Query serializes the scope back to canonical query parameters (used by
// hx-push-url deep links and fragment requests).
func (s Scope) Query() url.Values {
	q := url.Values{}
	if len(s.Symbols) > 0 {
		q.Set("symbols", strings.Join(s.Symbols, ","))
	}
	if len(s.Strategies) > 0 {
		q.Set("strategies", strings.Join(s.Strategies, ","))
	}
	q.Set("window", s.WindowKey)
	q.Set("sort", s.SortKey)
	return q
}
