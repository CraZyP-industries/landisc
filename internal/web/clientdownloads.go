package web

import (
	"bytes"
	"fmt"
	"net/http"
	"time"

	"github.com/CraZyP-industries/landisc/internal/safediscshim"
)

type clientFile struct {
	name  string
	label string
	mime  string
}

var clientFiles = []clientFile{
	{safediscshim.InstallerName, "SafeDiscShim 0.9.0 installer for Windows 10 and 11", "application/octet-stream"},
	{safediscshim.SourceName, "SafeDiscShim 0.9.0 source code (.tar.gz)", "application/gzip"},
	{safediscshim.LicenseName, "SafeDiscShim license (GPL-3.0-or-later with additional permission)", "text/plain; charset=utf-8"},
	{safediscshim.NoticeName, "SafeDiscShim author credit and notice", "text/plain; charset=utf-8"},
}

// Loading verifies the small bundle (about 4 MB). The installer is served
// only together with the corresponding source, license and notice.
func init() {
	for _, name := range safediscshim.DependencySources {
		clientFiles = append(clientFiles, clientFile{name, "SafeDiscShim dependency source: " + name, "application/gzip"})
	}
}

func (s *Server) clientDownloads(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path == "/clients" {
		http.Redirect(w, r, "/clients/", http.StatusMovedPermanently)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")

	if r.URL.Path == "/clients/" {
		s.clientDownloadsPage(w, r)
		return
	}
	for _, f := range clientFiles {
		if r.URL.Path != "/clients/safediscshim/"+f.name {
			continue
		}
		bundle, err := safediscshim.Load(s.SafeDiscShimDir)
		if err != nil {
			if s.Log != nil {
				s.Log.Warn("SafeDiscShim download unavailable", "err", err)
			}
			http.Error(w, "SafeDiscShim is unavailable on this LanDisc server. See docs/safediscshim.md.", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", f.mime)
		if f.name == safediscshim.InstallerName || f.mime == "application/gzip" {
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", f.name))
		}
		http.ServeContent(w, r, f.name, time.Time{}, bytes.NewReader(bundle[f.name]))
		return
	}
	http.NotFound(w, r)
}

func (s *Server) clientDownloadsPage(w http.ResponseWriter, r *http.Request) {
	var body bytes.Buffer
	fmt.Fprint(&body, `<HTML><HEAD><META HTTP-EQUIV="Content-Type" CONTENT="text/html; charset=utf-8"><TITLE>LanDisc client downloads</TITLE></HEAD><BODY BGCOLOR="#FFFFFF" TEXT="#000000"><H1>LanDisc client downloads</H1>`)
	fmt.Fprint(&body, `<H2>SafeDiscShim 0.9.0 (Windows 10 and 11, pre-release)</H2>`)
	fmt.Fprint(&body, `<P>SafeDiscShim is a separate, free program by RibShark. It replaces the old SafeDisc driver that Windows 10 and 11 no longer load. Games still check for their original disc.</P>`)
	fmt.Fprint(&body, `<P>This is a pre-release. LanDisc has not tested it with a real game. Antivirus programs may flag it. Plain ISO images do not pass the SafeDisc disc check yet.</P>`)
	fmt.Fprint(&body, `<P>Copyright 2024 RibShark. Licensed under GPL-3.0-or-later with an additional permission. LanDisc itself remains under the MIT License.</P>`)
	if _, err := safediscshim.Load(s.SafeDiscShimDir); err != nil {
		fmt.Fprint(&body, `<P>SafeDiscShim is not available on this server. The administrator can fetch it with <CODE>landiscd fetch-safediscshim</CODE>.</P>`)
	} else {
		fmt.Fprint(&body, `<UL>`)
		for _, f := range clientFiles {
			fmt.Fprintf(&body, `<LI><A HREF="/clients/safediscshim/%s">%s</A></LI>`, f.name, f.label)
		}
		fmt.Fprintf(&body, `</UL><P>Installer SHA-256: <CODE>%s</CODE></P>`, safediscshim.InstallerSHA)
	}
	fmt.Fprint(&body, `<H2>Other clients</H2><UL><LI><A HREF="https://github.com/CraZyP-industries/landisc/blob/main/clients/README.md">LanDisc client guides and downloads</A></LI><LI><A HREF="https://github.com/CraZyP-industries/landisc/releases">LanDisc releases</A></LI></UL><P><A HREF="/">Back to LanDisc</A></P></BODY></HTML>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method != http.MethodHead {
		w.Write(body.Bytes())
	}
}
