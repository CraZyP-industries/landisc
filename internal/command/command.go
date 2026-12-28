// Package command parses and runs the plain-text disc commands shared by the
// Telnet menu, the _LANDISC COMMAND.TXT watcher and LANDISC.BAT.
package command

import (
	"fmt"
	"strings"

	"github.com/CraZyP-industries/landisc/internal/slots"
)

// Engine is the subset of the slot manager used by commands.
type Engine interface {
	Slots() []slots.Slot
	Load(slot, image, actor string) (slots.Slot, error)
	Eject(slot, actor string) (slots.Slot, error)
	LibraryList() []LibraryItem
	Rescan() error
}

// LibraryItem is one library entry for listings.
type LibraryItem struct {
	Index int
	Path  string
	Label string
}

// Result is the outcome of one command.
type Result struct {
	Output string
	Quit   bool
	Err    error
}

// Split breaks a command line into words, honoring double quotes.
func Split(line string) []string {
	var out []string
	var cur strings.Builder
	inQ := false
	have := false
	for _, r := range line {
		switch {
		case r == '"':
			inQ = !inQ
			have = true
		case (r == ' ' || r == '\t') && !inQ:
			if have {
				out = append(out, cur.String())
				cur.Reset()
				have = false
			}
		default:
			cur.WriteRune(r)
			have = true
		}
	}
	if have {
		out = append(out, cur.String())
	}
	return out
}

// Run executes one command line.
func Run(e Engine, line, actor string) Result {
	line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
	if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(strings.ToUpper(line), "REM ") {
		return Result{}
	}
	args := Split(line)
	if len(args) == 0 {
		return Result{}
	}
	cmd := strings.ToUpper(args[0])
	switch cmd {
	case "LIST", "LIBRARY", "DIR", "B":
		return Result{Output: FormatLibrary(e.LibraryList())}
	case "STATUS", "S", "SLOTS":
		return Result{Output: FormatSlots(e.Slots())}
	case "LOAD", "L", "MOUNT", "SWAP", "INSERT":
		if len(args) < 3 {
			return Result{Err: fmt.Errorf("usage: LOAD <slot> <image|#number>"), Output: "ERR usage: LOAD <slot> <image|#number>"}
		}
		image := strings.Join(args[2:], " ")
		s, err := e.Load(args[1], image, actor)
		if err != nil {
			return Result{Err: err, Output: "ERR " + err.Error()}
		}
		return Result{Output: fmt.Sprintf("OK loaded %s into %s. Refresh the folder on your computer.", s.Image, s.Name)}
	case "EJECT", "E", "UNLOAD":
		if len(args) < 2 {
			return Result{Err: fmt.Errorf("usage: EJECT <slot>"), Output: "ERR usage: EJECT <slot>"}
		}
		s, err := e.Eject(args[1], actor)
		if err != nil {
			return Result{Err: err, Output: "ERR " + err.Error()}
		}
		return Result{Output: fmt.Sprintf("OK ejected %s.", s.Name)}
	case "RESCAN":
		if err := e.Rescan(); err != nil {
			return Result{Err: err, Output: "ERR " + err.Error()}
		}
		return Result{Output: "OK library rescanned."}
	case "HELP", "?":
		return Result{Output: Help()}
	case "QUIT", "EXIT", "Q", "BYE":
		return Result{Quit: true, Output: "Bye."}
	}
	err := fmt.Errorf("unknown command %q", args[0])
	return Result{Err: err, Output: "ERR " + err.Error() + " (type HELP)"}
}

// Help returns command help text.
func Help() string {
	return strings.Join([]string{
		"Commands:",
		"  LIST                 list library images",
		"  STATUS               show slots",
		"  LOAD <slot> <image>  load image (path, file name or #number) into slot (disc1 or 1)",
		"  EJECT <slot>         empty a slot",
		"  RESCAN               rescan the library",
		"  QUIT                 close the session",
	}, "\n")
}

// FormatSlots renders a slot table.
func FormatSlots(ss []slots.Slot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-4s %-8s %-16s %s\n", "Slot", "Name", "Disc", "Image")
	for _, s := range ss {
		label := s.Label
		img := s.Image
		if s.Image == "" {
			label = "(empty)"
			img = "-"
		}
		fmt.Fprintf(&b, "%-4d %-8s %-16s %s\n", s.Number, s.Name, trunc(label, 16), img)
		if s.LastError != "" {
			fmt.Fprintf(&b, "     last error: %s\n", s.LastError)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// FormatLibrary renders the numbered library.
func FormatLibrary(items []LibraryItem) string {
	if len(items) == 0 {
		return "(library is empty)"
	}
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "%4d  %-40s %s\n", it.Index, it.Path, it.Label)
	}
	return strings.TrimRight(b.String(), "\n")
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
