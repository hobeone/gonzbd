package api

import (
	"crypto/subtle"
	"net/http"
)

// modeEntry binds a handler function to its required access level.
type modeEntry struct {
	handler func(w http.ResponseWriter, r *http.Request)
	level   AccessLevel
}

// modeTable maps mode= values to their handlers and access levels.
// Populated by Server.registerModes during construction.
type modeTable map[string]modeEntry

// handleAPI is the single /api endpoint. It extracts mode= from the
// query string or POST form body, looks it up in the mode table,
// enforces auth, and dispatches to the handler.
//
// Third-party apps (Sonarr, Radarr, NZB360, etc.) may send mode as a
// POST form field rather than a URL query parameter. The body-size
// limit is already enforced by the middleware's MaxBytesReader, so
// parsing the form body here is safe from DoS.
func (s *Server) handleAPI(w http.ResponseWriter, r *http.Request) {
	mode := r.URL.Query().Get("mode")
	if mode == "" && r.Method == http.MethodPost {
		mode = formValue(r, "mode")
	}
	if mode == "" {
		s.respondError(w, http.StatusBadRequest, "missing mode parameter")
		return
	}

	entry, ok := s.modes[mode]
	if !ok {
		s.respondError(w, http.StatusBadRequest, "unknown mode: "+mode)
		return
	}

	_, fromCookie := apiKeyFromRequest(r)
	if fromCookie && r.Method != http.MethodPost {
		name := r.URL.Query().Get("name")
		if isStateChangingMode(mode, name) {
			s.respondError(w, http.StatusMethodNotAllowed, "POST method required for state-changing endpoints when authenticated via cookie")
			return
		}
	}

	level := callerLevel(r, s.getAuth())
	if level < entry.level {
		if level == 0 {
			s.respondError(w, http.StatusUnauthorized, "API key required")
		} else {
			s.respondError(w, http.StatusForbidden, "insufficient access level")
		}
		return
	}

	entry.handler(w, r)
}

// registerModes populates the mode dispatch table with the built-in
// handlers. Steps 6.2-6.4 expand this list with queue, history, config,
// control, and misc mode handlers.
func (s *Server) registerModes() {
	// Third-party/SABnzbd-compat-only modes: these are registered and fully
	// functional but are NOT called by the bundled Svelte UI (ui/src/lib/api.ts).
	// They exist for compatibility with third-party clients (Sonarr, Radarr,
	// NZB360, sabnzbd-api clients) that talk to the legacy mode-dispatch API
	// directly. Do not remove them as "dead code" — a traceability audit
	// confirmed the UI uses the WebSocket telemetry channel instead of polling
	// these HTTP endpoints, so their absence from ui/src/lib/api.ts is evidence
	// of the transport in use rather than of a dead endpoint:
	//   - server_stats  (UI gets this via ui/src/lib/stores/telemetry.svelte.ts)
	//   - fullstatus, watched_now, disconnect, addlocalfile, addurl
	s.modes = modeTable{
		"version": {handler: s.modeVersion, level: LevelOpen},
		"health":  {handler: s.modeHealth, level: LevelOpen},
		// "auth" is deliberately LevelOpen (unauthenticated): SABnzbd's
		// mode=auth lets a caller probe whether a key is the api_key,
		// the nzb_key, or invalid, with no prior authentication. That
		// makes it a key-validity oracle in principle, but modeAuth
		// below uses constant-time comparison and the 64-bit keyspace
		// (see newAPIKey in internal/config/defaults.go) makes online
		// brute force impractical. This is required for SABnzbd parity
		// — third-party clients (Sonarr, Radarr, NZB360) call it to
		// classify a configured key before using it. Accepted risk,
		// tracked as issue #112 (S6).
		"auth":               {handler: s.modeAuth, level: LevelOpen},
		"queue":              {handler: s.modeQueue, level: LevelProtected},
		"addfile":            {handler: s.modeAddFile, level: LevelProtected},
		"addurl":             {handler: s.modeAddURL, level: LevelProtected},
		"addlocalfile":       {handler: s.modeAddLocalFile, level: LevelAdmin},
		"history":            {handler: s.modeHistory, level: LevelProtected},
		"history_script_log": {handler: s.modeHistoryScriptLog, level: LevelAdmin},
		// Status modes
		//
		// status_overview reveals the same host paths as about (see below), so
		// it takes the same level. The web UI's status page is its only UI
		// caller: `git grep -n 'apiUrl(.status_overview' -- ui/src` returns
		// 1 line, in api.ts.
		"status_overview": {handler: s.modeStatusOverview, level: LevelAdmin},
		"fullstatus":      {handler: s.modeFullStatus, level: LevelProtected},
		"status":          {handler: s.modeStatus, level: LevelProtected},
		"warnings":        {handler: s.modeWarnings, level: LevelProtected},
		"server_stats":    {handler: s.modeServerStats, level: LevelProtected},
		// Config modes
		"config":     {handler: s.modeConfig, level: LevelAdmin},
		"get_config": {handler: s.modeGetConfig, level: LevelAdmin},
		"set_config": {handler: s.modeSetConfig, level: LevelAdmin},
		// speedlimit is a SABnzbd top-level mode alias for
		// config&name=speedlimit; some clients (e.g. NZB360) call it
		// directly. Same handler, same behavior.
		"speedlimit": {handler: s.configSpeedLimit, level: LevelAdmin},
		// Control modes
		"pause":      {handler: s.modePause, level: LevelAdmin},
		"resume":     {handler: s.modeResume, level: LevelAdmin},
		"shutdown":   {handler: s.modeShutdown, level: LevelAdmin},
		"restart":    {handler: s.modeRestart, level: LevelAdmin},
		"disconnect": {handler: s.modeDisconnect, level: LevelAdmin},
		"pause_pp":   {handler: s.modePausePP, level: LevelAdmin},
		"resume_pp":  {handler: s.modeResumePP, level: LevelAdmin},
		// Misc modes
		// about reveals config_path, every configured directory and the
		// resolved tool paths, so the upload-only NZB key must not reach it.
		// The web UI's session cookie is LevelAdmin, and its About dialog is
		// the only UI caller: `git grep -n 'mode=about' -- ui/src` returns
		// 2 lines, the fetch in AboutDialog.svelte and a comment in api.ts.
		"about":       {handler: s.modeAbout, level: LevelAdmin},
		"get_cats":    {handler: s.modeGetCats, level: LevelProtected},
		"get_scripts": {handler: s.modeGetScripts, level: LevelProtected},
		"browse":      {handler: s.modeBrowse, level: LevelAdmin},
		"watched_now": {handler: s.modeWatchedNow, level: LevelProtected},
	}
}

// sabnzbdAPIVersion is the SABnzbd release whose API generation gonzbd
// implements. It is deliberately NOT gonzbd's own build version: mode=version
// is a protocol-generation identifier that clients feature-gate on. Bump it
// when gonzbd's API surface actually reaches a later SABnzbd generation, never
// to track a gonzbd release.
//
// Sonarr and Radarr each carry a Sabnzbd.cs whose version handling was
// identical when this was written (checked against both projects' `develop`
// branches on 2026-09-07). It parses this with an unanchored
// `(?<major>\d+)\.(?<minor>\d+)\.(?<patch>\d+|x)` and rejects a non-match as
// "Unknown Version: <raw>". Two gates then read the parsed value, and both
// names below are Sonarr/Radarr's own, not this tree's:
//
//   - TestConnectionAndVersion requires Major >= 1 or Minor >= 7.
//   - GetCategories requires HasVersion(2, 0) before it will resolve a
//     relative complete_dir via mode=fullstatus. Below 2.0 it reads
//     default_root_folder off mode=queue instead, which gonzbd never emits
//     (`git grep -n 'root_folder["]' -- '*.go'` finds 0 — the bracket keeps
//     the pattern from matching its own comment).
//
// Reporting the build version failed both: "dev" matched no digits, and a
// pre-1.0 tag would parse yet still fall short of each threshold.
//
//doccite:ok TestConnectionAndVersion — Sonarr/Radarr's C# test, not a Go test here
const sabnzbdAPIVersion = "4.5.3"

// modeVersion returns the SABnzbd API generation gonzbd implements. No auth
// required. gonzbd's own build version is reported by mode=about,
// mode=status_overview and mode=status&name=build_info instead.
func (s *Server) modeVersion(w http.ResponseWriter, _ *http.Request) {
	respondOK(w, "version", sabnzbdAPIVersion)
}

// modeAuth validates the supplied API key and returns its type.
// Matches Python's _api_auth behavior: returns "apikey", "nzbkey", or
// "badkey" depending on what was supplied. See the LevelOpen rationale
// on the "auth" entry in registerModes for why this is safe unauthenticated.
func (s *Server) modeAuth(w http.ResponseWriter, r *http.Request) {
	key, _ := apiKeyFromRequest(r)
	if key == "" {
		respondOK(w, "auth", "apikey")
		return
	}
	auth := s.getAuth()
	// Use constant-time comparison to prevent timing attacks.
	// This endpoint is LevelOpen (unauthenticated).
	switch {
	case subtle.ConstantTimeCompare([]byte(key), []byte(auth.APIKey)) == 1:
		respondOK(w, "auth", "apikey")
	case subtle.ConstantTimeCompare([]byte(key), []byte(auth.NZBKey)) == 1:
		respondOK(w, "auth", "nzbkey")
	default:
		respondOK(w, "auth", "badkey")
	}
}
