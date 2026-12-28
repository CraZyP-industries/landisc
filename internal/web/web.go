// Package web serves the HTML 3.2 legacy UI, the modern UI, the JSON REST API,
// slot directory listings and raw image downloads.
package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CraZyP-industries/landisc/internal/command"
	"github.com/CraZyP-industries/landisc/internal/library"
	"github.com/CraZyP-industries/landisc/internal/slots"
)

// Server holds HTTP dependencies.
type Server struct {
	Mgr             *slots.Manager
	Engine          command.Engine
	AllowGetActions bool
	LegacyCharset   string
	RawImages       bool
	Password        string
	Started         time.Time
	Version         string
	Services        func() map[string]bool
	Log             *slog.Logger
}

// Handler returns the root handler.
func (s *Server) Handler() http.Handler {
	if s.LegacyCharset == "" {
		s.LegacyCharset = "iso-8859-1"
	}
	if s.Log == nil {
		s.Log = slog.Default()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.legacyIndex)
	mux.HandleFunc("/legacy", s.legacyIndex)
	mux.HandleFunc("/legacy/", s.legacyIndex)
	mux.HandleFunc("/swap", s.legacySwap)
	mux.HandleFunc("/library", s.legacyLibrary)
	mux.HandleFunc("/do", s.doAction)
	mux.HandleFunc("/status.txt", s.statusText)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		io.WriteString(w, "ok\n")
	})
	mux.HandleFunc("/ui", s.modernUI)
	mux.HandleFunc("/ui/", s.modernUI)
	mux.HandleFunc("/app", s.modernUI)
	mux.HandleFunc("/app/", s.modernUI)
	mux.HandleFunc("/slots/", s.slotFiles)
	mux.HandleFunc("/images/", s.imageFiles)

	mux.HandleFunc("/api/v1/status", s.apiStatus)
	mux.HandleFunc("/api/v1/images", s.apiImages)
	mux.HandleFunc("/api/v1/library", s.apiImages)
	mux.HandleFunc("/api/v1/library/rescan", s.apiRescan)
	mux.HandleFunc("/api/v1/slots", s.apiSlots)
	mux.HandleFunc("/api/v1/slots/", s.apiSlot)
	return s.wrap(mux)
}

func (s *Server) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor == 1 && r.ProtoMinor == 0 {
			w.Header().Set("Connection", "close")
		}
		if s.Password != "" && (strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/ui") || strings.HasPrefix(r.URL.Path, "/app")) {
			_, pw, ok := r.BasicAuth()
			if !ok || pw != s.Password {
				w.Header().Set("WWW-Authenticate", `Basic realm="LanDisc"`)
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// ---------- legacy HTML 3.2 ----------

type legacyData struct {
	Slots   []slots.Slot
	Images  []library.Image
	Slot    string
	Message string
	Error   bool
	Charset string
}

var legacyFuncs = template.FuncMap{
	"disc": func(s slots.Slot) string {
		if s.Image == "" {
			return "(empty)"
		}
		if s.Label != "" {
			return s.Label
		}
		return s.Image
	},
	"img": func(s slots.Slot) string {
		if s.Image == "" {
			return "-"
		}
		return s.Image
	},
}

var legacyTmpl = template.Must(template.New("legacy").Funcs(legacyFuncs).Parse(`
{{define "head"}}<HTML><HEAD><TITLE>LanDisc{{if .Slot}} - {{.Slot}}{{end}}</TITLE></HEAD>
<BODY BGCOLOR="#FFFFFF" TEXT="#000000">
<H1>LanDisc</H1>
{{if .Message}}<P><B>{{.Message}}</B></P>{{end}}
{{end}}
{{define "foot"}}<P><A HREF="/">Slots</A> | <A HREF="/library">Library</A> | <A HREF="/ui">Modern UI</A></P>
</BODY></HTML>
{{end}}
{{define "index"}}{{template "head" .}}
<TABLE BORDER="1" CELLPADDING="3">
<TR><TH>Slot</TH><TH>Disc</TH><TH>Image</TH><TH>State</TH><TH>Action</TH></TR>
{{range .Slots}}<TR><TD>{{.Name}}</TD><TD>{{disc .}}</TD><TD>{{img .}}</TD><TD>{{.State}}</TD><TD><A HREF="/swap?slot={{.Name}}">{{if .Image}}Change{{else}}Load{{end}}</A>{{if .LastError}}<BR>{{.LastError}}{{end}}</TD></TR>
{{end}}</TABLE>
{{template "foot" .}}{{end}}
{{define "swap"}}{{template "head" .}}
<H2>Slot {{.Slot}}</H2>
<FORM METHOD="POST" ACTION="/swap">
<INPUT TYPE="HIDDEN" NAME="slot" VALUE="{{.Slot}}">
<P>Disc image: <SELECT NAME="image">
{{range .Images}}<OPTION VALUE="{{.Path}}">{{.Index}}: {{.Path}}{{if .Label}} ({{.Label}}){{end}}</OPTION>
{{end}}</SELECT></P>
<P><INPUT TYPE="SUBMIT" NAME="action" VALUE="Load"> <INPUT TYPE="SUBMIT" NAME="action" VALUE="Eject"></P>
</FORM>
{{template "foot" .}}{{end}}
{{define "library"}}{{template "head" .}}
<H2>Library</H2>
<TABLE BORDER="1" CELLPADDING="3">
<TR><TH>#</TH><TH>Image</TH><TH>Label</TH><TH>Format</TH></TR>
{{range .Images}}<TR><TD>{{.Index}}</TD><TD><A HREF="/images/{{.Path}}">{{.Path}}</A></TD><TD>{{.Label}}</TD><TD>{{.Format}}</TD></TR>
{{end}}</TABLE>
{{template "foot" .}}{{end}}
{{define "result"}}{{template "head" .}}
{{template "foot" .}}{{end}}
`))

func (s *Server) renderLegacy(w http.ResponseWriter, r *http.Request, name string, d legacyData, status int) {
	d.Charset = s.LegacyCharset
	w.Header().Set("Content-Type", "text/html; charset="+s.LegacyCharset)
	w.WriteHeader(status)
	if err := legacyTmpl.ExecuteTemplate(w, name, d); err != nil {
		s.Log.Warn("template", "err", err)
	}
}

func (s *Server) legacyIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/legacy" && r.URL.Path != "/legacy/" {
		http.NotFound(w, r)
		return
	}
	s.renderLegacy(w, r, "index", legacyData{Slots: s.Mgr.Slots()}, http.StatusOK)
}

func (s *Server) legacySwap(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		s.applySwap(w, r, r.Form.Get("slot"), r.Form.Get("image"), r.Form.Get("action"))
		return
	}
	slot := r.URL.Query().Get("slot")
	st, err := s.Mgr.Get(slot)
	if err != nil {
		s.renderLegacy(w, r, "result", legacyData{Message: "Unknown slot: " + slot, Error: true}, http.StatusNotFound)
		return
	}
	s.renderLegacy(w, r, "swap", legacyData{Slot: st.Name, Images: s.Mgr.Library().List()}, http.StatusOK)
}

func (s *Server) applySwap(w http.ResponseWriter, r *http.Request, slot, image, action string) {
	var msg string
	status := http.StatusOK
	if strings.EqualFold(action, "eject") {
		st, err := s.Mgr.Eject(slot, "web")
		if err != nil {
			msg, status = "Eject failed: "+err.Error(), statusFor(err)
		} else {
			msg = "Ejected " + st.Name + "."
		}
	} else {
		st, err := s.Mgr.Load(slot, image, "web")
		if err != nil {
			msg, status = "Load failed: "+err.Error(), statusFor(err)
		} else {
			msg = "Loaded " + st.Image + " into " + st.Name + ". Refresh the folder on your computer."
		}
	}
	d := legacyData{Slots: s.Mgr.Slots(), Message: msg, Error: status != http.StatusOK}
	s.renderLegacy(w, r, "index", d, status)
}

func (s *Server) legacyLibrary(w http.ResponseWriter, r *http.Request) {
	s.renderLegacy(w, r, "library", legacyData{Images: s.Mgr.Library().List()}, http.StatusOK)
}

func (s *Server) doAction(w http.ResponseWriter, r *http.Request) {
	if !s.AllowGetActions {
		http.Error(w, "GET actions are disabled", http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	s.applySwap(w, r, q.Get("slot"), q.Get("image"), q.Get("action"))
}

func (s *Server) statusText(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=us-ascii")
	io.WriteString(w, strings.ReplaceAll(command.FormatSlots(s.Mgr.Slots()), "\n", "\r\n")+"\r\n")
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, slots.ErrSlotNotFound), errors.Is(err, slots.ErrImageNotFound):
		return http.StatusNotFound
	case errors.Is(err, slots.ErrCacheFull):
		return http.StatusInsufficientStorage
	}
	return http.StatusBadRequest
}

// ---------- file serving ----------

func (s *Server) slotFiles(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/slots/")
	name, sub, _ := strings.Cut(rest, "/")
	if name == "" {
		var b strings.Builder
		b.WriteString("<HTML><HEAD><TITLE>LanDisc slots</TITLE></HEAD><BODY><H1>Slots</H1><UL>")
		for _, st := range s.Mgr.Slots() {
			fmt.Fprintf(&b, "<LI><A HREF=\"/slots/%s/\">%s</A></LI>", st.Name, st.Name)
		}
		b.WriteString("</UL></BODY></HTML>")
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, b.String())
		return
	}
	st, err := s.Mgr.Get(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if sub == "" && !strings.HasSuffix(r.URL.Path, "/") {
		http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
		return
	}
	root := s.Mgr.ViewPath(st.Name)
	serveUnder(w, r, root, sub, "/slots/"+st.Name+"/")
}

func (s *Server) imageFiles(w http.ResponseWriter, r *http.Request) {
	if !s.RawImages {
		http.NotFound(w, r)
		return
	}
	sub := strings.TrimPrefix(r.URL.Path, "/images/")
	serveUnder(w, r, s.Mgr.Library().Root(), sub, "/images/")
}

// serveUnder serves files under root with an HTML 3.2 directory listing.
func serveUnder(w http.ResponseWriter, r *http.Request, root, sub, urlPrefix string) {
	sub = path.Clean("/" + sub)
	full := filepath.Join(root, filepath.FromSlash(sub))
	rel, err := filepath.Rel(root, full)
	if err != nil || strings.HasPrefix(rel, "..") {
		http.NotFound(w, r)
		return
	}
	// Resolve symlinks and make sure the result stays inside root.
	if real, err := filepath.EvalSymlinks(full); err == nil {
		realRoot, _ := filepath.EvalSymlinks(root)
		if rr, err := filepath.Rel(realRoot, real); err != nil || strings.HasPrefix(rr, "..") {
			http.NotFound(w, r)
			return
		}
	}
	fi, err := os.Stat(full)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !fi.IsDir() {
		f, err := os.Open(full)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
		return
	}
	if !strings.HasSuffix(r.URL.Path, "/") {
		http.Redirect(w, r, r.URL.Path+"/", http.StatusMovedPermanently)
		return
	}
	ents, err := os.ReadDir(full)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	sort.Slice(ents, func(i, j int) bool { return ents[i].Name() < ents[j].Name() })
	w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
	var b strings.Builder
	b.WriteString("<HTML><HEAD><TITLE>Index of " + template.HTMLEscapeString(r.URL.Path) + "</TITLE></HEAD><BODY><H1>Index of " + template.HTMLEscapeString(r.URL.Path) + "</H1><UL>")
	if sub != "/" {
		b.WriteString("<LI><A HREF=\"../\">..</A></LI>")
	}
	for _, e := range ents {
		n := e.Name()
		href := url.PathEscape(n)
		label := template.HTMLEscapeString(n)
		if e.IsDir() {
			href += "/"
			label += "/"
		}
		fmt.Fprintf(&b, "<LI><A HREF=\"%s\">%s</A></LI>", href, label)
	}
	b.WriteString("</UL><P><A HREF=\"/\">LanDisc</A></P></BODY></HTML>")
	io.WriteString(w, b.String())
}

// ---------- REST API ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func apiError(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": msg}})
}

func errCode(err error) string {
	switch {
	case errors.Is(err, slots.ErrSlotNotFound):
		return "slot_not_found"
	case errors.Is(err, slots.ErrImageNotFound):
		return "image_not_found"
	case errors.Is(err, slots.ErrCacheFull):
		return "cache_full"
	}
	return "bad_request"
}

func (s *Server) apiStatus(w http.ResponseWriter, r *http.Request) {
	services := map[string]bool{}
	if s.Services != nil {
		services = s.Services()
	}
	used, cap := s.Mgr.CacheUsage()
	writeJSON(w, 200, map[string]any{
		"name":           "LanDisc",
		"version":        s.Version,
		"uptime_seconds": int(time.Since(s.Started).Seconds()),
		"slots":          len(s.Mgr.Slots()),
		"images":         len(s.Mgr.Library().List()),
		"services":       services,
		"cache_bytes":    used,
		"cache_max":      cap,
	})
}

func (s *Server) apiImages(w http.ResponseWriter, r *http.Request) {
	imgs := s.Mgr.Library().List()
	q := strings.ToLower(r.URL.Query().Get("q"))
	plat := strings.ToLower(r.URL.Query().Get("platform"))
	out := []library.Image{}
	for _, im := range imgs {
		if q != "" && !strings.Contains(strings.ToLower(im.Path+" "+im.Label), q) {
			continue
		}
		if plat != "" && im.Platform != plat {
			continue
		}
		out = append(out, im)
	}
	writeJSON(w, 200, out)
}

func (s *Server) apiRescan(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		apiError(w, 405, "method_not_allowed", "POST required")
		return
	}
	if err := s.Mgr.Library().Rescan(); err != nil {
		apiError(w, 500, "rescan_failed", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"images": len(s.Mgr.Library().List())})
}

func (s *Server) apiSlots(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.Mgr.Slots())
}

func imageFromRequest(r *http.Request) string {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "application/json") {
		var body struct {
			Image string `json:"image"`
		}
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body)
		if body.Image != "" {
			return body.Image
		}
	}
	_ = r.ParseForm()
	return r.Form.Get("image")
}

func (s *Server) apiSlot(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/slots/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 || parts[0] == "" {
		apiError(w, 404, "slot_not_found", "no slot")
		return
	}
	name := parts[0]
	action := ""
	if len(parts) > 1 {
		action = parts[1]
	}
	switch {
	case action == "" && r.Method == http.MethodGet:
		st, err := s.Mgr.Get(name)
		if err != nil {
			apiError(w, 404, "slot_not_found", err.Error())
			return
		}
		writeJSON(w, 200, st)
	case action == "" && r.Method == http.MethodPut:
		s.apiLoad(w, r, name)
	case action == "" && r.Method == http.MethodDelete:
		s.apiEject(w, name)
	case action == "load" && r.Method == http.MethodPost:
		s.apiLoad(w, r, name)
	case action == "eject" && r.Method == http.MethodPost:
		s.apiEject(w, name)
	default:
		apiError(w, 405, "method_not_allowed", "unsupported method or action")
	}
}

func (s *Server) apiLoad(w http.ResponseWriter, r *http.Request, name string) {
	img := imageFromRequest(r)
	st, err := s.Mgr.Load(name, img, "api")
	if err != nil {
		apiError(w, statusFor(err), errCode(err), err.Error())
		return
	}
	writeJSON(w, 200, st)
}

func (s *Server) apiEject(w http.ResponseWriter, name string) {
	st, err := s.Mgr.Eject(name, "api")
	if err != nil {
		apiError(w, statusFor(err), errCode(err), err.Error())
		return
	}
	writeJSON(w, 200, st)
}

// ---------- modern UI ----------

func (s *Server) modernUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	io.WriteString(w, modernHTML)
}

const modernHTML = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>LanDisc</title>
<style>
body{font-family:system-ui,sans-serif;margin:0;background:#f4f1ea;color:#222}
header{background:#2b3a55;color:#fff;padding:14px 22px}header h1{margin:0;font-size:22px}
main{padding:18px 22px;max-width:1100px;margin:auto}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(240px,1fr));gap:14px}
.card{background:#fff;border-radius:10px;padding:14px;box-shadow:0 1px 3px rgba(0,0,0,.15)}
.card h3{margin:0 0 6px}.muted{color:#666;font-size:13px}
select,input,button{font:inherit;padding:5px 8px;margin-top:6px}
button{cursor:pointer;border:1px solid #2b3a55;background:#2b3a55;color:#fff;border-radius:6px}
button.eject{background:#fff;color:#2b3a55}
#msg{margin:10px 0;min-height:20px}
table{border-collapse:collapse;width:100%;background:#fff}td,th{border-bottom:1px solid #ddd;padding:6px;text-align:left}
a{color:#2b3a55}
</style></head>
<body><header><h1>LanDisc <small id="ver"></small></h1></header>
<main>
<p>Network disc changer. After a swap, refresh the disc folder on your computer. <a href="/legacy">Legacy HTML 3.2 UI</a></p>
<div id="msg"></div>
<div class="grid" id="slots"></div>
<h2>Library</h2>
<p><input id="q" placeholder="Search library"> <button onclick="rescan()">Rescan</button></p>
<table><thead><tr><th>#</th><th>Image</th><th>Label</th><th>Format</th><th>Size</th></tr></thead><tbody id="lib"></tbody></table>
</main>
<script>
let images=[];
const esc=s=>String(s??"").replace(/[&<>"']/g,c=>({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c]));
function msg(t,bad){const m=document.getElementById("msg");m.textContent=t;m.style.color=bad?"#a00":"#060"}
async function api(p,o){const r=await fetch(p,o);const j=await r.json().catch(()=>({}));if(!r.ok)throw new Error(j.error?j.error.message:r.statusText);return j}
async function loadSlots(){
 const slots=await api("/api/v1/slots");
 const el=document.getElementById("slots");
 const opts=images.map(i=>'<option value="'+esc(i.path)+'">'+i.index+": "+esc(i.path)+"</option>").join("");
 el.innerHTML=slots.map(s=>'<div class="card"><h3>'+esc(s.name)+'</h3><div>'+(s.image?esc(s.label||s.image):"<i>empty</i>")+'</div><div class="muted">'+esc(s.image||"-")+' &middot; gen '+s.generation+'</div>'+(s.last_error?'<div style="color:#a00">'+esc(s.last_error)+'</div>':'')+'<select id="sel-'+esc(s.name)+'">'+opts+'</select><br><button onclick="load(''+esc(s.name)+'')">Load</button> <button class="eject" onclick="eject(''+esc(s.name)+'')">Eject</button> <a href="/slots/'+esc(s.name)+'/">Browse</a></div>').join("");
}
async function loadLib(){
 images=await api("/api/v1/images");
 const q=document.getElementById("q").value.toLowerCase();
 document.getElementById("lib").innerHTML=images.filter(i=>(i.path+" "+(i.label||"")).toLowerCase().includes(q)).map(i=>'<tr><td>'+i.index+'</td><td><a href="/images/'+encodeURI(i.path)+'">'+esc(i.path)+'</a></td><td>'+esc(i.label)+'</td><td>'+esc(i.format)+'</td><td>'+i.size+'</td></tr>').join("");
}
async function load(n){const img=document.getElementById("sel-"+n).value;try{const s=await api("/api/v1/slots/"+encodeURIComponent(n)+"/load",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({image:img})});msg("Loaded "+s.image+" into "+s.name)}catch(e){msg(e.message,true)}loadSlots()}
async function eject(n){try{await api("/api/v1/slots/"+encodeURIComponent(n)+"/eject",{method:"POST"});msg("Ejected "+n)}catch(e){msg(e.message,true)}loadSlots()}
async function rescan(){try{await api("/api/v1/library/rescan",{method:"POST"});await loadLib();await loadSlots();msg("Library rescanned")}catch(e){msg(e.message,true)}}
document.getElementById("q").addEventListener("input",loadLib);
(async()=>{try{const st=await api("/api/v1/status");document.getElementById("ver").textContent=st.version}catch(e){}await loadLib();await loadSlots();setInterval(loadSlots,4000)})();
</script></body></html>`
