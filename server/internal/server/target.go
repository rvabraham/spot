package server

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/rvabraham/spot/server/internal/session"
	"github.com/rvabraham/spot/server/sdk/apitypes"
)

type TargetSearch struct {
	Kinds   []string `json:"kinds"`
	Context struct {
		Session apitypes.SessionID `json:"session_id"`
		Block   apitypes.BlockID   `json:"block_id"`
		Client  string             `json:"client_id"`
	} `json:"context"`
	Scope *struct {
		Session string `json:"session"`
		Window  string `json:"window"`
	} `json:"scope"`
}

type targetCandidate struct {
	Kind    string             `json:"kind"`
	Session apitypes.SessionID `json:"session_id,omitzero"`
	Window  apitypes.WindowID  `json:"window_id,omitzero"`
	Layer   apitypes.LayerID   `json:"layer_id,omitzero"`
	Block   apitypes.BlockID   `json:"block_id,omitzero"`
	Client  string             `json:"client_id,omitempty"`
	Label   string             `json:"label"`
	Ordinal int                `json:"ordinal,omitempty"`
	Where   string             `json:"where,omitempty"`
}

func targetCandidateID(t targetCandidate) string {
	switch t.Kind {
	case "block":
		return t.Block.String()
	case "window":
		return t.Window.String()
	case "session":
		return t.Session.String()
	default:
		return t.Client
	}
}

type targetResult struct {
	Query      string            `json:"query"`
	Status     string            `json:"status"`
	Target     *targetCandidate  `json:"target,omitempty"`
	Reason     string            `json:"reason,omitempty"`
	Candidates []targetCandidate `json:"candidates,omitempty"`
}

func resolveCandidate(query, reason string, matches []targetCandidate) targetResult {
	result := targetResult{Query: query, Reason: reason}
	switch len(matches) {
	case 0:
		result.Status = "not_found"
	case 1:
		result.Status, result.Target, result.Reason = "resolved", &matches[0], ""
	default:
		result.Status, result.Candidates = "ambiguous", matches
	}
	return result
}

func validateTargetKinds(q TargetSearch) error {
	if len(q.Kinds) == 0 {
		return errors.New("bad_request: kinds is required")
	}
	seen := make(map[string]bool)
	for _, kind := range q.Kinds {
		if !slices.Contains([]string{"session", "window", "block", "client"}, kind) || seen[kind] || kind == "client" && len(q.Kinds) > 1 {
			return errors.New("bad_request: invalid target kinds")
		}
		seen[kind] = true
	}
	if q.Scope != nil && (seen["session"] || q.Scope.Window != "" && (len(q.Kinds) != 1 || !seen["block"]) ||
		strings.ContainsFunc(q.Scope.Session, unicode.IsControl) || strings.ContainsFunc(q.Scope.Window, unicode.IsControl)) {
		return errors.New("bad_request: invalid target scope")
	}
	return nil
}

type targetPools struct {
	records                   []session.Record
	sessions, windows, blocks []targetCandidate
	caller                    apitypes.SessionID
	focusBlock                apitypes.BlockID
	windowScope               apitypes.WindowID
	candidates                []targetCandidate
	scopedSessions            []targetCandidate
}

func (t *Targets) buildTargetPools(q TargetSearch) (targetPools, *targetResult, error) {
	var data targetPools
	if err := validateTargetKinds(q); err != nil {
		return data, nil, err
	}
	for _, r := range t.records() {
		data.records = append(data.records, r)
		data.sessions = append(data.sessions, targetCandidate{Kind: "session", Session: r.SessionID, Label: string(r.Label)})
		data.windows = append(data.windows, t.collectWindowTargets(r)...)
		data.blocks = append(data.blocks, t.collectBlockTargets(r)...)
	}
	data.caller, data.focusBlock = t.callerSession(data, q)
	windowSession, clientSession, scopeFailure := t.selectTargetSessions(data, q)
	if scopeFailure != nil {
		return data, scopeFailure, nil
	}
	for _, candidate := range data.sessions {
		if windowSession.IsZero() || candidate.Session == windowSession {
			data.scopedSessions = append(data.scopedSessions, candidate)
		}
	}
	windows := filterTargetSession(data.windows, windowSession)
	blocks := filterTargetSession(data.blocks, windowSession)
	if q.Scope != nil && strings.TrimSpace(q.Scope.Window) != "" {
		raw := strings.TrimSpace(q.Scope.Window)
		matches := matchTarget(windows, raw)
		if len(matches) != 1 {
			fail := resolveCandidate(raw, "window_scope", matches)
			return data, &fail, nil
		}
		data.windowScope = matches[0].Window
		blocks = slices.DeleteFunc(slices.Clone(blocks), func(b targetCandidate) bool { return b.Window != data.windowScope })
	}
	for _, kind := range q.Kinds {
		switch kind {
		case "session":
			data.candidates = append(data.candidates, data.sessions...)
		case "window":
			data.candidates = append(data.candidates, windows...)
		case "block":
			data.candidates = append(data.candidates, blocks...)
		case "client":
			data.candidates = append(data.candidates, t.buildClientPools(clientSession)...)
		}
	}
	for i, t := range data.candidates {
		var where string
		if t.Kind == "block" {
			where = "detached"
			if wi := slices.IndexFunc(windows, func(w targetCandidate) bool { return w.Window == t.Window }); wi >= 0 {
				where = "window " + strconv.Itoa(windows[wi].Ordinal)
			}
		}
		if (t.Kind == "window" || t.Kind == "block") && len(data.scopedSessions) > 1 {
			si := slices.IndexFunc(data.scopedSessions, func(s targetCandidate) bool { return s.Session == t.Session })
			if si >= 0 {
				if where == "" {
					where = "in " + data.scopedSessions[si].Label
				} else {
					where += " of " + data.scopedSessions[si].Label
				}
			}
		}
		data.candidates[i].Where = where
	}
	return data, nil, nil
}

func filterTargetSession(items []targetCandidate, id apitypes.SessionID) []targetCandidate {
	if id.IsZero() {
		return items
	}
	var result []targetCandidate
	for _, item := range items {
		if item.Session == id {
			result = append(result, item)
		}
	}
	return result
}

func (t *Targets) selectTargetSessions(data targetPools, q TargetSearch) (apitypes.SessionID, apitypes.SessionID, *targetResult) {
	if q.Scope == nil || strings.TrimSpace(q.Scope.Session) == "" {
		return data.caller, apitypes.SessionID{}, nil
	}
	raw := strings.TrimSpace(q.Scope.Session)
	matches := t.matchSession(data, raw)
	if len(matches) != 1 {
		fail := resolveCandidate(raw, "session_scope", matches)
		return apitypes.SessionID{}, apitypes.SessionID{}, &fail
	}
	return matches[0].Session, matches[0].Session, nil
}

func (t *Targets) matchSession(data targetPools, query string) []targetCandidate {
	if strings.HasPrefix(strings.ToLower(query), "block:") {
		return t.resolveSessionByBlock(data, query)
	}
	return matchTarget(data.sessions, query)
}

func (t *Targets) blockSessionIndex(data targetPools) map[string]targetCandidate {
	index := make(map[string]targetCandidate, len(data.blocks))
	for _, b := range data.blocks {
		key := strings.ToLower(targetCandidateID(b))
		if _, seen := index[key]; !seen {
			index[key] = b
		}
	}
	return index
}

func (t *Targets) resolveSessionByBlock(data targetPools, query string) []targetCandidate {
	block, ok := t.blockSessionIndex(data)[strings.ToLower(query)]
	if !ok {
		return nil
	}
	return filterTargetSession(data.sessions, block.Session)
}

func isTargetHex(query string) bool {
	return !strings.ContainsFunc(strings.ToLower(query), func(r rune) bool { return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') })
}

func targetHexID(t targetCandidate) string {
	_, id, _ := strings.Cut(targetCandidateID(t), ":")
	return strings.ReplaceAll(id, "-", "")
}

func matchTarget(targets []targetCandidate, query string) []targetCandidate {
	if query == "" {
		return nil
	}
	find := func(matcher func(targetCandidate) bool) []targetCandidate {
		var found []targetCandidate
		for _, t := range targets {
			if matcher(t) {
				found = append(found, t)
			}
		}
		return found
	}
	if prefix, _, ok := strings.Cut(strings.ToLower(query), ":"); ok && slices.Contains([]string{"session", "window", "block", "client"}, prefix) {
		return find(func(t targetCandidate) bool { return strings.EqualFold(targetCandidateID(t), query) })
	}
	if found := find(func(t targetCandidate) bool { return strings.EqualFold(t.Label, query) }); len(found) > 0 {
		return found
	}
	if n, err := strconv.Atoi(query); err == nil && n > 0 {
		if found := find(func(t targetCandidate) bool { return t.Kind == "window" && t.Ordinal == n }); len(found) > 0 {
			return found
		}
	}
	if len(query) >= 4 && len(query) <= 32 && isTargetHex(query) {
		return find(func(t targetCandidate) bool {
			return strings.HasSuffix(strings.ToLower(targetHexID(t)), strings.ToLower(query))
		})
	}
	return nil
}

// ? Native default resolution also uses principal-specific focus and client state.
func (data targetPools) resolveDefault(q TargetSearch) ([]targetCandidate, string) {
	var kind string
	for _, k := range []string{"block", "window", "session", "client"} {
		if slices.Contains(q.Kinds, k) {
			kind = k
			break
		}
	}
	if kind == "session" {
		if len(data.sessions) == 0 {
			return nil, "no sessions"
		}
		return resolveDefaultSession(data.sessions, data.caller), ""
	}
	if kind == "client" {
		return resolveDefaultClient(data.candidates, q.Context.Client), ""
	}
	if len(data.scopedSessions) != 1 {
		return data.scopedSessions, "default_session"
	}
	r := data.records[slices.IndexFunc(data.records, func(r session.Record) bool { return r.SessionID == data.scopedSessions[0].Session })]
	window := data.windowScope
	if window.IsZero() {
		window = r.ActiveWindowID
		for _, block := range data.blocks {
			if block.Block == data.focusBlock && block.Session == r.SessionID {
				if kind == "block" {
					return []targetCandidate{block}, ""
				}
				if !block.Window.IsZero() {
					window = block.Window
				}
				break
			}
		}
	}
	if kind == "window" {
		return resolveDefaultWindow(data.candidates, window), ""
	}
	return resolveDefaultBlock(data.candidates, r, window), ""
}

func resolveDefaultSession(sessions []targetCandidate, caller apitypes.SessionID) []targetCandidate {
	return filterTargetSession(sessions, caller)
}

func resolveDefaultClient(candidates []targetCandidate, client string) []targetCandidate {
	return matchTarget(candidates, client)
}

func resolveDefaultWindow(candidates []targetCandidate, window apitypes.WindowID) []targetCandidate {
	return matchTarget(candidates, window.String())
}

func resolveDefaultBlock(candidates []targetCandidate, r session.Record, window apitypes.WindowID) []targetCandidate {
	for _, w := range r.Windows {
		if w.WindowID == window {
			return matchTarget(candidates, w.FocusedBlockID.String())
		}
	}
	return nil
}

func (t *Targets) Resolve(ctx context.Context, args TargetResolveInput) (TargetResolveOutput, error) {
	return t.resolve(ctx, args)
}

func (t *Targets) resolve(_ context.Context, args TargetResolveInput) (TargetResolveOutput, error) {
	if len(args.Queries) == 0 {
		return TargetResolveOutput{}, errors.New("bad_request: queries is required")
	}
	data, scopeFailure, err := t.buildTargetPools(args.TargetSearch)
	if err != nil {
		return TargetResolveOutput{}, err
	}
	results := make([]targetResult, 0, len(args.Queries))
	for _, raw := range args.Queries {
		if strings.ContainsFunc(raw, unicode.IsControl) {
			return TargetResolveOutput{}, errors.New("bad_request: control character in query")
		}
		query := strings.TrimSpace(raw)
		if scopeFailure != nil {
			results = append(results, scopeFailureOutput(raw, *scopeFailure))
			continue
		}
		var matches []targetCandidate
		var reason string
		switch {
		case query == "":
			matches, reason = data.resolveDefault(args.TargetSearch)
		case slices.Contains(args.Kinds, "session") && !slices.Contains(args.Kinds, "block") && strings.HasPrefix(strings.ToLower(query), "block:"):
			matches = t.matchSession(data, query)
		default:
			matches = matchTarget(data.candidates, query)
		}
		results = append(results, resolveCandidate(raw, reason, matches))
	}
	return TargetResolveOutput{Results: results}, nil
}

func scopeFailureOutput(query string, fail targetResult) targetResult {
	fail.Query = query
	return fail
}

type targetCompletion struct {
	Value  string          `json:"value"`
	Form   string          `json:"form"`
	Target targetCandidate `json:"target"`
}

func (t *Targets) Complete(ctx context.Context, args TargetCompleteInput) (TargetCompleteOutput, error) {
	return t.complete(ctx, args)
}

func (t *Targets) complete(_ context.Context, args TargetCompleteInput) (TargetCompleteOutput, error) {
	if strings.ContainsFunc(args.Prefix, unicode.IsControl) {
		return TargetCompleteOutput{}, fmt.Errorf("bad_request: control character in prefix")
	}
	data, scopeFailure, err := t.buildTargetPools(args.TargetSearch)
	if err != nil {
		return TargetCompleteOutput{}, err
	}
	result := []targetCompletion{}
	if scopeFailure == nil {
		prefix := strings.ToLower(strings.TrimSpace(args.Prefix))
		for _, kind := range args.Kinds {
			var labels, positions, ids []targetCompletion
			for _, t := range data.candidates {
				if t.Kind != kind {
					continue
				}
				if t.Label != "" && strings.HasPrefix(strings.ToLower(t.Label), prefix) {
					labels = append(labels, targetCompletion{t.Label, "label", t})
				}
				if t.Ordinal > 0 {
					value := strconv.Itoa(t.Ordinal)
					if strings.HasPrefix(value, prefix) {
						positions = append(positions, targetCompletion{value, "ordinal", t})
					}
				}
				id := targetCandidateShortID(t)
				if id != "" && isTargetHex(prefix) && strings.HasPrefix(id, prefix) {
					ids = append(ids, targetCompletion{id, "id", t})
				}
			}
			sortValue := func(a, b targetCompletion) int {
				return strings.Compare(strings.ToLower(a.Value), strings.ToLower(b.Value))
			}
			slices.SortStableFunc(labels, sortValue)
			slices.SortStableFunc(positions, func(a, b targetCompletion) int { return a.Target.Ordinal - b.Target.Ordinal })
			slices.SortStableFunc(ids, sortValue)
			result = append(result, labels...)
			result = append(result, positions...)
			result = append(result, ids...)
		}
	}
	return TargetCompleteOutput{Completions: result}, nil
}

type TargetResolveInput struct {
	TargetSearch
	Queries []string `json:"queries"`
}
type TargetCompleteInput struct {
	TargetSearch
	Prefix string `json:"prefix"`
}
type TargetResult = targetResult
type TargetCompletion = targetCompletion
type TargetResolveOutput struct {
	Results []targetResult `json:"results"`
}
type TargetCompleteOutput struct {
	Completions []targetCompletion `json:"completions"`
}

type Targets struct {
	records       func() []session.Record
	clients       func(apitypes.SessionID) []ClientView
	includeLayers bool
}

func NewTargets(records func() []session.Record, clients func(apitypes.SessionID) []ClientView) *Targets {
	return &Targets{records: records, clients: clients}
}

func (t *Targets) WithLayers() *Targets {
	t.includeLayers = true
	return t
}

func (t *Targets) Register(router *Router) {
	router.methods["target.resolve"] = apiMethod{handler: typedHandler(t.resolve)}
	router.methods["target.complete"] = apiMethod{handler: typedHandler(t.complete)}
}

func (t *Targets) collectWindowTargets(r session.Record) []targetCandidate {
	out := make([]targetCandidate, 0, len(r.Windows))
	for i, w := range r.Windows {
		out = append(out, targetCandidate{Kind: "window", Session: r.SessionID, Window: w.WindowID, Label: string(w.Label), Ordinal: i + 1})
	}
	return out
}

// ? Project placement from the clean record rather than reading native session views.
func (t *Targets) collectBlockTargets(r session.Record) []targetCandidate {
	type placement struct {
		window apitypes.WindowID
		layer  apitypes.LayerID
	}
	placed := make(map[apitypes.BlockID]placement)
	var walk func(*session.NodeRecord, placement)
	walk = func(n *session.NodeRecord, at placement) {
		if n == nil {
			return
		}
		if n.Split != nil {
			walk(n.Split.Before, at)
			walk(n.Split.After, at)
			return
		}
		placed[n.BlockID] = at
	}
	for _, w := range r.Windows {
		walk(w.Tiled.Root, placement{w.WindowID, w.Tiled.LayerID})
		for _, layer := range w.Floating {
			walk(layer.Root, placement{w.WindowID, layer.LayerID})
		}
	}
	out := make([]targetCandidate, 0, len(r.Blocks))
	for _, b := range r.Blocks {
		at := placed[b.BlockID]
		item := targetCandidate{Kind: "block", Session: r.SessionID, Window: at.window, Block: b.BlockID, Label: string(b.Label)}
		if t.includeLayers {
			item.Layer = at.layer
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b targetCandidate) int { return strings.Compare(targetCandidateID(a), targetCandidateID(b)) })
	return out
}

func (t *Targets) callerSession(p targetPools, q TargetSearch) (apitypes.SessionID, apitypes.BlockID) {
	if !q.Context.Block.IsZero() {
		if b, ok := t.blockSessionIndex(p)[q.Context.Block.String()]; ok {
			return b.Session, b.Block
		}
	}
	for _, s := range p.sessions {
		if s.Session == q.Context.Session {
			return s.Session, apitypes.BlockID{}
		}
	}
	return apitypes.SessionID{}, apitypes.BlockID{}
}

func (t *Targets) buildClientPools(sessionID apitypes.SessionID) []targetCandidate {
	if t.clients == nil {
		return nil
	}
	return t.collectClientTargets(t.clients(sessionID))
}

func (t *Targets) collectClientTargets(clients []ClientView) []targetCandidate {
	out := make([]targetCandidate, 0, len(clients))
	for _, c := range clients {
		out = append(out, targetCandidate{Kind: "client", Client: c.ClientID, Label: c.Info.Label})
	}
	return out
}

func targetCandidateShortID(t targetCandidate) string {
	id := targetHexID(t)
	if len(id) < 6 {
		return ""
	}
	return id[len(id)-6:]
}
