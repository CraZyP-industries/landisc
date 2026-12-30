package rawdisc

import (
	"bufio"
	"os"
	"sort"
	"strconv"
	"strings"
)

// CCDTOC returns the recorded lead-in TOC as MMC full TOC descriptors.
// It returns nil if the control file does not contain a complete TOC.
func (d *Disc) CCDTOC() [][11]byte { return d.ccdTOC }

func loadCCDTOC(path string) [][11]byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var entries []map[string]int
	var cur map[string]int
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			cur = nil
			if strings.HasPrefix(strings.ToUpper(strings.Trim(line, "[]")), "ENTRY") {
				cur = map[string]int{"Session": 1}
				entries = append(entries, cur)
				if len(entries) > 1024 {
					return nil
				}
			}
			continue
		}
		if cur == nil {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		switch k {
		case "Session", "Point", "ADR", "Control", "TrackNo", "AMin", "ASec", "AFrame", "Zero", "PMin", "PSec", "PFrame":
			n, err := strconv.ParseInt(strings.TrimSpace(v), 0, 16)
			if err != nil || n < 0 || n > 255 {
				return nil
			}
			cur[k] = int(n)
		}
	}
	if sc.Err() != nil {
		return nil
	}
	var out [][11]byte
	seen := map[[3]byte]bool{}
	first := map[int]bool{}
	for _, e := range entries {
		adr := e["ADR"]
		if adr != 1 && adr != 5 {
			continue
		}
		if adr == 5 && e["Point"] >= 1 && e["Point"] <= 0x40 {
			continue
		}
		key := [3]byte{byte(e["Session"]), byte(adr), byte(e["Point"])}
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, [11]byte{
			byte(e["Session"]), byte(adr<<4 | e["Control"]&15), byte(e["TrackNo"]), byte(e["Point"]),
			byte(e["AMin"]), byte(e["ASec"]), byte(e["AFrame"]), 0,
			byte(e["PMin"]), byte(e["PSec"]), byte(e["PFrame"]),
		})
		if e["Session"] == 1 && adr == 1 {
			first[e["Point"]] = true
		}
	}
	if !first[0xa0] || !first[0xa1] || !first[0xa2] {
		return nil
	}
	rank := func(p byte) int {
		if p >= 0xa0 && p <= 0xaf {
			return int(p) - 0x200
		}
		return int(p)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i][0] != out[j][0] {
			return out[i][0] < out[j][0]
		}
		return rank(out[i][3]) < rank(out[j][3])
	})
	return out
}
