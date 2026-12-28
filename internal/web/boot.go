package web

import (
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/CraZyP-industries/landisc/internal/bootdb"
	"github.com/CraZyP-industries/landisc/internal/library"
	"github.com/CraZyP-industries/landisc/internal/slots"
)

func (s *Server) bootClients(w http.ResponseWriter, r *http.Request) {
	if s.Boot == nil {
		apiError(w, 404, "boot_disabled", "boot catalog is not available")
		return
	}
	if r.Method != http.MethodGet {
		apiError(w, 405, "method_not_allowed", "GET required")
		return
	}
	type row struct {
		bootdb.Client
		Profile            *bootdb.Entry `json:"profile,omitempty"`
		RecommendedInstall string        `json:"recommended_installer,omitempty"`
	}
	out := []row{}
	for _, c := range s.Boot.Clients() {
		item := row{Client: c}
		if c.MatchedRule != "" {
			for _, e := range s.Boot.Catalog() {
				if e.ID == c.MatchedRule {
					ee := e
					item.Profile = &ee
					break
				}
			}
		}
		item.RecommendedInstall = s.recommend(c, item.Profile)
		out = append(out, item)
	}
	writeJSON(w, 200, out)
}

func (s *Server) bootClient(w http.ResponseWriter, r *http.Request) {
	if s.Boot == nil {
		apiError(w, 404, "boot_disabled", "boot catalog is not available")
		return
	}
	if r.Method != http.MethodPut {
		apiError(w, 405, "method_not_allowed", "PUT required")
		return
	}
	mac := strings.TrimPrefix(r.URL.Path, "/api/v1/boot/clients/")
	var body struct {
		Label            *string `json:"label"`
		OSFamily         *string `json:"os_family"`
		RecommendedImage *string `json:"recommended_image"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil {
		apiError(w, 400, "bad_request", "invalid JSON")
		return
	}
	c, err := s.Boot.Pin(mac, body.Label, body.OSFamily, body.RecommendedImage)
	if err != nil {
		apiError(w, 400, "bad_request", err.Error())
		return
	}
	writeJSON(w, 200, c)
}

func (s *Server) bootHardware(w http.ResponseWriter, r *http.Request) {
	if s.Boot == nil {
		apiError(w, 404, "boot_disabled", "boot catalog is not available")
		return
	}
	writeJSON(w, 200, s.Boot.Catalog())
}

func (s *Server) profileFor(c bootdb.Client) *bootdb.Entry {
	if s.Boot == nil || c.MatchedRule == "" {
		return nil
	}
	for _, e := range s.Boot.Catalog() {
		if e.ID == c.MatchedRule {
			ee := e
			return &ee
		}
	}
	return nil
}

func (s *Server) recommend(c bootdb.Client, profile *bootdb.Entry) string {
	imgs := s.Mgr.Library().List()
	if c.RecommendedImage != "" {
		for _, im := range imgs {
			if im.Path == c.RecommendedImage || strings.EqualFold(im.Path, c.RecommendedImage) {
				return im.Path
			}
		}
	}
	families := []string{}
	if c.OSFamily != "" {
		families = append(families, c.OSFamily)
	}
	if profile != nil {
		families = append(families, profile.OSFamilies...)
	}
	if c.Lookup != nil {
		families = append(families, c.Lookup.OSFamilies...)
	}
	if len(families) == 0 {
		families = bootdb.FallbackFamilies(c.Platform, c.Arch, c.Manufacturer)
	}
	for _, fam := range families {
		for _, im := range imgs {
			if bootdb.FamilyMatches(fam, im.Path, im.Label, im.Platform) {
				return im.Path
			}
		}
	}
	return ""
}

func ipxeEscape(s string) string {
	s = strings.ReplaceAll(s, "\\", "")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return s
}

func (s *Server) bootIPXE(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	mac := q.Get("mac")
	var client bootdb.Client
	if s.Boot != nil {
		client = s.Boot.Observe(mac, q.Get("manufacturer"), q.Get("product"), q.Get("arch"), q.Get("platform"))
	} else {
		client = bootdb.Client{Manufacturer: q.Get("manufacturer"), Product: q.Get("product"), Arch: q.Get("arch"), Platform: q.Get("platform")}
	}
	profile := s.profileFor(client)
	rec := s.recommend(client, profile)
	ret := q.Get("return")
	if ret == "" {
		ret = "tftp://${next-server}/pxe/ipxe/menu.ipxe"
	}
	name := strings.TrimSpace(client.Manufacturer + " " + client.Product)
	if client.Label != "" {
		name = client.Label
	} else if profile != nil {
		name = profile.Name
	} else if client.Lookup != nil && client.Lookup.Name != "" {
		name = client.Lookup.Name
	}
	if name == "" {
		name = "unknown machine"
	}
	var b strings.Builder
	b.WriteString("#!ipxe\n")
	b.WriteString("menu LanDisc\n")
	b.WriteString("item --gap Detected: " + ipxeEscape(name) + "\n")
	defaultItem := ""
	if rec != "" {
		defaultItem = "recommended"
		b.WriteString("item --key r recommended Recommended: " + ipxeEscape(rec) + "\n")
	}
	b.WriteString("item --gap Loaded slots\n")
	for _, sl := range s.Mgr.Slots() {
		label := sl.Name + ": empty"
		if sl.Image != "" {
			label = sl.Name + ": " + sl.Image
			if sl.Label != "" {
				label = sl.Name + ": " + sl.Label
			}
		}
		b.WriteString("item slot-" + sl.Name + " " + ipxeEscape(label) + "\n")
		if sl.Image != "" {
			b.WriteString("item keep-" + sl.Name + " " + ipxeEscape(label) + " (keep attached)\n")
		}
	}
	b.WriteString("item --gap Library installers\n")
	n := 0
	for _, im := range s.Mgr.Library().List() {
		if n >= 40 {
			break
		}
		id := fmt.Sprintf("img-%d", im.Index)
		b.WriteString("item " + id + " " + ipxeEscape(im.Path) + "\n")
		b.WriteString("item keep-" + id + " " + ipxeEscape(im.Path) + " (keep attached)\n")
		n++
	}
	b.WriteString("item back Back to RetroNAS menu\n")
	if defaultItem != "" {
		b.WriteString("choose --default " + defaultItem + " selected || goto back\n")
	} else {
		b.WriteString("choose selected || goto back\n")
	}
	b.WriteString("goto ${selected}\n")
	host := httpHost(r)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	port := s.iscsiPort()
	prefix := s.iqnPrefix()
	if rec != "" {
		b.WriteString(":recommended\n")
		b.WriteString(s.chainLoad(host, rec, false, ret))
	}
	for _, sl := range s.Mgr.Slots() {
		iqn := prefix + ":" + sl.Name
		b.WriteString(":slot-" + sl.Name + "\n")
		if sl.Image == "" {
			b.WriteString("echo Slot " + sl.Name + " is empty\n")
			b.WriteString("goto start\n")
		} else {
			b.WriteString("sanboot --drive 0x81 iscsi:" + host + ":" + port + "::0:" + iqn + " || goto failed\n")
		}
		if sl.Image != "" {
			b.WriteString(":keep-" + sl.Name + "\n")
			b.WriteString("sanboot --keep --drive 0x81 iscsi:" + host + ":" + port + "::0:" + iqn + " || goto failed\n")
			b.WriteString("sanboot --drive 0x80 || exit\n")
		}
	}
	for _, im := range s.Mgr.Library().List() {
		if im.Index > 40 {
			break
		}
		id := fmt.Sprintf("img-%d", im.Index)
		b.WriteString(":" + id + "\n")
		b.WriteString(s.chainLoad(host, im.Path, false, ret))
		b.WriteString(":keep-" + id + "\n")
		b.WriteString(s.chainLoad(host, im.Path, true, ret))
	}
	b.WriteString(":back\n")
	b.WriteString("chain " + ret + " || exit\n")
	b.WriteString(":failed\n")
	b.WriteString("echo Boot failed\n")
	b.WriteString("sleep 3\n")
	b.WriteString("chain " + ret + " || exit\n")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	io.WriteString(w, b.String())
}

func (s *Server) chainLoad(host, image string, keep bool, ret string) string {
	k := "0"
	if keep {
		k = "1"
	}
	slot := s.InstallSlot
	if slot == "" {
		slot = "install"
	}
	u := "http://" + host + ":" + s.httpPort(host) + "/boot/ipxe-load?slot=" + url.QueryEscape(slot) + "&image=" + url.QueryEscape(image) + "&keep=" + k + "&return=" + url.QueryEscape(ret)
	// Host header already includes port when the client sent one. Avoid doubling.
	if strings.Contains(host, ":") {
		u = "http://" + host + "/boot/ipxe-load?slot=" + url.QueryEscape(slot) + "&image=" + url.QueryEscape(image) + "&keep=" + k + "&return=" + url.QueryEscape(ret)
	}
	return "chain " + u + " || goto failed\n"
}

func (s *Server) httpPort(host string) string {
	if s.HTTPPort != "" {
		return s.HTTPPort
	}
	return "8080"
}

func httpHost(r *http.Request) string {
	h := r.Host
	if h == "" {
		h = "${next-server}"
	}
	return h
}

func (s *Server) netdrivePort() string {
	if s.NetDrivePort != "" {
		return s.NetDrivePort
	}
	return "2002"
}

func (s *Server) iscsiPort() string {
	if s.ISCSIPort != "" {
		return s.ISCSIPort
	}
	return "3260"
}

func (s *Server) iqnPrefix() string {
	if s.IQNPrefix != "" {
		return s.IQNPrefix
	}
	return "iqn.2026-12.productions.crazyp.landisc"
}

func (s *Server) bootIPXELoad(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	slot := q.Get("slot")
	if slot == "" {
		slot = s.InstallSlot
	}
	if slot == "" {
		slot = "install"
	}
	image := q.Get("image")
	keep := q.Get("keep") == "1"
	ret := q.Get("return")
	if ret == "" {
		ret = "tftp://${next-server}/pxe/ipxe/menu.ipxe"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if image == "" {
		io.WriteString(w, "#!ipxe\necho No image specified\nchain "+ret+" || exit\n")
		return
	}
	if _, err := s.Mgr.Load(slot, image, "ipxe"); err != nil {
		io.WriteString(w, "#!ipxe\necho "+ipxeEscape(err.Error())+"\nchain "+ret+" || exit\n")
		return
	}
	host := httpHost(r)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	iqn := s.iqnPrefix() + ":" + slot
	var b strings.Builder
	b.WriteString("#!ipxe\n")
	if keep {
		b.WriteString("sanboot --keep --drive 0x81 iscsi:" + host + ":" + s.iscsiPort() + "::0:" + iqn + " || goto failed\n")
		b.WriteString("sanboot --drive 0x80 || exit\n")
	} else {
		b.WriteString("sanboot --drive 0x81 iscsi:" + host + ":" + s.iscsiPort() + "::0:" + iqn + " || goto failed\n")
	}
	b.WriteString(":failed\n")
	b.WriteString("echo Boot failed\n")
	b.WriteString("chain " + ret + " || exit\n")
	io.WriteString(w, b.String())
}

func macEraOf(im library.Image, catalog []bootdb.Entry) string {
	hay := strings.ToLower(im.Path + " " + im.Label)
	switch {
	case strings.Contains(hay, "68k") || strings.Contains(hay, "system 7") || strings.Contains(hay, "macos7"):
		return "68k"
	case strings.Contains(hay, "intel"):
		return "Intel"
	case strings.Contains(hay, "macosx") || strings.Contains(hay, "os x") || strings.Contains(hay, "tiger") || strings.Contains(hay, "panther") || strings.Contains(hay, "leopard"):
		return "PowerPC OS X"
	case im.Mac || im.Platform == "mac" || strings.HasPrefix(strings.ToLower(im.Path), "mac/"):
		return "PowerPC OS 8/9"
	default:
		return ""
	}
}

func (s *Server) bootMac(w http.ResponseWriter, r *http.Request) {
	slot := s.InstallSlot
	if slot == "" {
		slot = "install"
	}
	msg := ""
	if r.Method == http.MethodPost {
		_ = r.ParseForm()
		image := r.Form.Get("image")
		if image != "" {
			if _, err := s.Mgr.Load(slot, image, "boot-mac"); err != nil {
				msg = err.Error()
			} else {
				msg = "Loaded " + image + " into " + slot
			}
		}
	}
	mac := r.URL.Query().Get("mac")
	var client bootdb.Client
	if s.Boot != nil && mac != "" {
		client = s.Boot.Observe(mac, r.URL.Query().Get("manufacturer"), r.URL.Query().Get("product"), r.URL.Query().Get("arch"), "mac")
	}
	profile := s.profileFor(client)
	rec := s.recommend(client, profile)
	groups := map[string][]library.Image{}
	order := []string{"68k", "PowerPC OS 8/9", "PowerPC OS X", "Intel"}
	var catalog []bootdb.Entry
	if s.Boot != nil {
		catalog = s.Boot.Catalog()
	}
	for _, im := range s.Mgr.Library().List() {
		era := macEraOf(im, catalog)
		if era == "" {
			continue
		}
		groups[era] = append(groups[era], im)
	}
	var b strings.Builder
	b.WriteString("<HTML><HEAD><TITLE>LanDisc Mac installers</TITLE></HEAD><BODY BGCOLOR=\"#FFFFFF\" TEXT=\"#000000\">\n")
	b.WriteString("<H1>LanDisc Mac installers</H1>\n")
	if msg != "" {
		b.WriteString("<P><B>" + html.EscapeString(msg) + "</B></P>\n")
	}
	if rec != "" {
		b.WriteString("<P>Recommended: <B>" + html.EscapeString(rec) + "</B></P>\n")
		b.WriteString(macLoadForm(slot, rec, "Load recommended"))
	}
	for _, era := range order {
		b.WriteString("<H2>" + html.EscapeString(era) + "</H2>\n")
		if len(groups[era]) == 0 {
			b.WriteString("<P>No images.</P>\n")
			continue
		}
		b.WriteString("<UL>\n")
		for _, im := range groups[era] {
			b.WriteString("<LI>" + html.EscapeString(im.Path))
			if im.Label != "" {
				b.WriteString(" (" + html.EscapeString(im.Label) + ")")
			}
			b.WriteString(" " + macLoadForm(slot, im.Path, "Load"))
			b.WriteString("</LI>\n")
		}
		b.WriteString("</UL>\n")
	}
	b.WriteString("</BODY></HTML>\n")
	w.Header().Set("Content-Type", "text/html; charset=iso-8859-1")
	io.WriteString(w, b.String())
}

func macLoadForm(slot, image, label string) string {
	return "<FORM METHOD=\"POST\" ACTION=\"/boot/mac\"><INPUT TYPE=\"HIDDEN\" NAME=\"image\" VALUE=\"" + html.EscapeString(image) + "\"><INPUT TYPE=\"SUBMIT\" VALUE=\"" + html.EscapeString(label) + "\"></FORM>"
}

var _ = slots.Slot{}
