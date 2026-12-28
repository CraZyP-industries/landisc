package appdb

import (
	"testing"
)

func TestDetectDukeNukem3DCatalogMatch(t *testing.T) {
	s, _ := openTest(t, "", LookupConfig{})
	lib := []LibraryImage{{Index: 1, Path: "dos/duke3d.iso", Label: "DN3D_REG"}}
	resp := s.Detect(DetectRequest{OS: "dos", Items: []DetectItem{
		{Name: "Duke Nukem 3D", Exe: `C:\DUKE3D\DUKE3D.EXE`, Folder: `C:\DUKE3D`},
	}}, lib)
	if resp.Summary.Total != 1 || resp.Summary.Yes != 1 {
		t.Fatalf("summary = %+v results %+v", resp.Summary, resp.Results)
	}
	dos := resp.Results[0]
	if dos.RequiresDisc != "yes" || dos.Confidence != "catalog" || dos.AppID != "dos-duke-nukem-3d" {
		t.Fatalf("dos duke = %+v", dos)
	}
	if dos.SuggestedImage != "dos/duke3d.iso" || dos.SuggestedRule == nil || dos.SuggestedRule.Image != "dos/duke3d.iso" || dos.SuggestedRule.Slot != "disc1" {
		t.Fatalf("dos duke suggestion = %+v rule %+v", dos, dos.SuggestedRule)
	}
	resp = s.Detect(DetectRequest{OS: "mac-classic", Items: []DetectItem{{Exe: "Duke Nukem 3D"}}}, nil)
	if r := resp.Results[0]; r.RequiresDisc != "yes" || r.AppID != "mac-duke-nukem-3d" {
		t.Fatalf("mac duke = %+v", r)
	}
}

func TestDetectHeuristicSafeDiscAndINI(t *testing.T) {
	s, _ := openTest(t, "", LookupConfig{})
	resp := s.Detect(DetectRequest{OS: "win98", Items: []DetectItem{
		{Name: "Unlisted Racer", Exe: "RACER.EXE", Folder: `C:\RACER`, Files: []string{"RACER.EXE", "secdrv.sys", `D:\CLCD32.DLL`}},
		{Name: "Unlisted Quest", Exe: "QUEST.EXE", ConfigSnippets: []string{"[Paths]", "CDDrive=E:\\", "VideoPath=E:\\VIDEO"}},
		{Name: "Plain Notepad", Exe: "NOTEPAD.EXE", Files: []string{"NOTEPAD.EXE"}, ConfigSnippets: []string{"SavePath=C:\\DOCS"}},
	}}, nil)
	if resp.Summary.Likely != 2 || resp.Summary.Unknown != 1 {
		t.Fatalf("summary = %+v results %+v", resp.Summary, resp.Results)
	}
	for _, r := range resp.Results[:2] {
		if r.RequiresDisc != "likely" || r.Confidence != "heuristic" || len(r.Reasons) == 0 || r.SuggestedRule == nil {
			t.Fatalf("heuristic result = %+v", r)
		}
	}
	if r := resp.Results[2]; r.RequiresDisc != "unknown" || r.Confidence != "none" || r.SuggestedRule != nil {
		t.Fatalf("plain result = %+v", r)
	}
}

func TestDetectLibraryCrossMatch(t *testing.T) {
	s, _ := openTest(t, "", LookupConfig{})
	lib := []LibraryImage{
		{Index: 1, Path: "win98/blood-unlisted.iso", Label: "BLOODPLASMA"},
		{Index: 2, Path: "dos/Oregon Trail Deluxe.iso", Label: ""},
	}
	resp := s.Detect(DetectRequest{OS: "dos", Items: []DetectItem{
		{Name: "Oregon Trail Deluxe", Exe: "OREGON.EXE"},
	}}, lib)
	r := resp.Results[0]
	if r.RequiresDisc != "likely" || r.Confidence != "library_match" || r.SuggestedImage != "dos/Oregon Trail Deluxe.iso" {
		t.Fatalf("library match = %+v", r)
	}
	if r.SuggestedRule == nil || r.SuggestedRule.Image != "dos/Oregon Trail Deluxe.iso" || r.SuggestedRule.Exe != "OREGON.EXE" {
		t.Fatalf("library rule = %+v", r.SuggestedRule)
	}
}
