package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/CraZyP-industries/landisc/internal/appdb"
)

// Apps is the app and game disc catalog used by /api/v1/apps.
type Apps interface {
	Catalog(osFamily, q string) []appdb.Entry
	Match(q appdb.Query, lib []appdb.LibraryImage) appdb.Match
	Rules(client string) ([]appdb.Rule, error)
	SetRules(client string, rules []appdb.Rule) ([]appdb.Rule, error)
	Detect(req appdb.DetectRequest, lib []appdb.LibraryImage) appdb.DetectResponse
}

func (s *Server) appsReady(w http.ResponseWriter) bool {
	if s.Apps == nil {
		apiError(w, 404, "apps_disabled", "app catalog is not available")
		return false
	}
	return true
}

func (s *Server) appLibrary() []appdb.LibraryImage {
	var out []appdb.LibraryImage
	for _, im := range s.Mgr.Library().List() {
		out = append(out, appdb.LibraryImage{Index: im.Index, Path: im.Path, Label: im.Label})
	}
	return out
}

func (s *Server) appsCatalog(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	if r.Method != http.MethodGet {
		apiError(w, 405, "method_not_allowed", "GET required")
		return
	}
	q := r.URL.Query()
	entries := s.Apps.Catalog(q.Get("os"), q.Get("q"))
	writeJSON(w, 200, map[string]any{"count": len(entries), "entries": entries})
}

func (s *Server) appsMatch(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	if r.Method != http.MethodGet {
		apiError(w, 405, "method_not_allowed", "GET required")
		return
	}
	q := r.URL.Query()
	exe := strings.TrimSpace(q.Get("exe"))
	if exe == "" {
		apiError(w, 400, "bad_request", "exe is required")
		return
	}
	client := strings.TrimSpace(q.Get("client"))
	if client != "" {
		if _, err := appdb.NormalizeClient(client); err != nil {
			apiError(w, 400, "bad_request", err.Error())
			return
		}
	}
	m := s.Apps.Match(appdb.Query{Exe: exe, Folder: q.Get("folder"), OS: q.Get("os"), Client: client}, s.appLibrary())
	writeJSON(w, 200, m)
}

// appsClientRules serves GET and PUT /api/v1/apps/clients/<id>/rules.
func (s *Server) appsClientRules(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/apps/clients/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 2 || parts[1] != "rules" || parts[0] == "" {
		apiError(w, 404, "not_found", "use /api/v1/apps/clients/<id>/rules")
		return
	}
	client, err := url.PathUnescape(parts[0])
	if err != nil {
		apiError(w, 400, "bad_request", "invalid client id")
		return
	}
	if _, err := appdb.NormalizeClient(client); err != nil {
		apiError(w, 400, "bad_request", err.Error())
		return
	}
	switch r.Method {
	case http.MethodGet:
		rules, err := s.Apps.Rules(client)
		if err != nil {
			apiError(w, 400, "bad_request", err.Error())
			return
		}
		id, _ := appdb.NormalizeClient(client)
		writeJSON(w, 200, map[string]any{"client": id, "rules": rules})
	case http.MethodPut:
		body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			apiError(w, 400, "bad_request", "could not read body")
			return
		}
		var rules []appdb.Rule
		trim := strings.TrimSpace(string(body))
		if strings.HasPrefix(trim, "[") {
			err = json.Unmarshal(body, &rules)
		} else {
			var wrapped struct {
				Rules []appdb.Rule `json:"rules"`
			}
			err = json.Unmarshal(body, &wrapped)
			rules = wrapped.Rules
		}
		if err != nil {
			apiError(w, 400, "bad_request", "invalid JSON")
			return
		}
		saved, err := s.Apps.SetRules(client, rules)
		if err != nil {
			apiError(w, 400, "bad_request", err.Error())
			return
		}
		id, _ := appdb.NormalizeClient(client)
		writeJSON(w, 200, map[string]any{"client": id, "rules": saved})
	default:
		apiError(w, 405, "method_not_allowed", "GET or PUT required")
	}
}

type launchRequest struct {
	Exe    string `json:"exe"`
	Folder string `json:"folder"`
	OS     string `json:"os"`
	Client string `json:"client"`
	Slot   string `json:"slot"`
	Image  string `json:"image"`
}

func (s *Server) appsLaunch(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	if r.Method != http.MethodPost {
		apiError(w, 405, "method_not_allowed", "POST required")
		return
	}
	var req launchRequest
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") || r.ContentLength != 0 {
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil && err != io.EOF {
			apiError(w, 400, "bad_request", "invalid JSON")
			return
		}
	}
	req.Exe = strings.TrimSpace(req.Exe)
	req.Image = strings.TrimSpace(req.Image)
	if req.Exe == "" && req.Image == "" {
		apiError(w, 400, "bad_request", "exe or image is required")
		return
	}
	if req.Client != "" {
		if _, err := appdb.NormalizeClient(req.Client); err != nil {
			apiError(w, 400, "bad_request", err.Error())
			return
		}
	}
	var match *appdb.Match
	if req.Exe != "" {
		m := s.Apps.Match(appdb.Query{Exe: req.Exe, Folder: req.Folder, OS: req.OS, Client: req.Client}, s.appLibrary())
		match = &m
	}
	slot := strings.ToLower(strings.TrimSpace(req.Slot))
	if slot == "" && match != nil && match.Rule != nil && match.Rule.Slot != "" {
		slot = match.Rule.Slot
	}
	if slot == "" {
		slot = "disc1"
	}
	image := req.Image
	if image == "" && match != nil {
		image = match.Image
	}
	if image == "" {
		writeJSON(w, 404, map[string]any{"error": map[string]string{"code": "no_match", "message": "no disc matched this program; pass image to choose one"}, "match": match})
		return
	}
	img, _, err := s.Mgr.Library().Resolve(image)
	if err != nil {
		apiError(w, 404, "image_not_found", err.Error())
		return
	}
	st, err := s.Mgr.Load(slot, img.Path, "apps")
	if err != nil {
		apiError(w, statusFor(err), errCode(err), err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"slot": st, "image": img.Path, "match": match})
}

// appsDetect serves POST /api/v1/apps/detect.
func (s *Server) appsDetect(w http.ResponseWriter, r *http.Request) {
	if !s.appsReady(w) {
		return
	}
	if r.Method != http.MethodPost {
		apiError(w, 405, "method_not_allowed", "POST required")
		return
	}
	var req appdb.DetectRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		apiError(w, 400, "bad_request", "invalid JSON")
		return
	}
	if req.Client != "" {
		if _, err := appdb.NormalizeClient(req.Client); err != nil {
			apiError(w, 400, "bad_request", err.Error())
			return
		}
	}
	if len(req.Items) > 1000 {
		apiError(w, 400, "bad_request", "at most 1000 items per request")
		return
	}
	writeJSON(w, 200, s.Apps.Detect(req, s.appLibrary()))
}
