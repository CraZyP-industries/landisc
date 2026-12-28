// Package telnet serves the plain-text swap menu and one-line command mode.
package telnet

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/CraZyP-industries/landisc/internal/command"
)

// Server is a Telnet/plain TCP control server.
type Server struct {
	Engine      command.Engine
	Password    string
	IdleTimeout time.Duration
	MaxSessions int

	sem chan struct{}
}

const banner = "LanDisc - network disc changer\r\n------------------------------\r\n"

// ListenAndServe listens on addr until ctx is cancelled.
func (s *Server) ListenAndServe(ctx context.Context, addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, ln)
}

// Serve serves an existing listener.
func (s *Server) Serve(ctx context.Context, ln net.Listener) error {
	if s.MaxSessions <= 0 {
		s.MaxSessions = 8
	}
	if s.IdleTimeout <= 0 {
		s.IdleTimeout = 10 * time.Minute
	}
	s.sem = make(chan struct{}, s.MaxSessions)
	go func() {
		<-ctx.Done()
		ln.Close()
	}()
	var wg sync.WaitGroup
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				wg.Wait()
				return nil
			}
			return err
		}
		select {
		case s.sem <- struct{}{}:
		default:
			io.WriteString(c, "LanDisc: too many sessions.\r\n")
			c.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-s.sem }()
			s.handle(c)
		}()
	}
}

// stripIAC removes Telnet negotiation sequences and returns data plus replies.
func stripIAC(b []byte) []byte {
	out := b[:0:0]
	for i := 0; i < len(b); i++ {
		if b[i] != 255 {
			if b[i] != 0 { // ignore NUL after CR
				out = append(out, b[i])
			}
			continue
		}
		if i+1 >= len(b) {
			break
		}
		cmd := b[i+1]
		i++
		if cmd >= 251 && cmd <= 254 { // WILL WONT DO DONT + option
			i++
		} else if cmd == 250 { // SB ... SE
			for i+1 < len(b) && !(b[i] == 255 && b[i+1] == 240) {
				i++
			}
			i++
		}
	}
	return out
}

type session struct {
	c   net.Conn
	r   *bufio.Reader
	s   *Server
	buf []byte
}

func (se *session) write(s string) {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\n", "\r\n")
	io.WriteString(se.c, s)
}

// readLine reads one line, accepting CR, LF or CRLF.
func (se *session) readLine() (string, error) {
	for {
		for i, b := range se.buf {
			if b == '\r' || b == '\n' {
				line := string(se.buf[:i])
				rest := se.buf[i+1:]
				if b == '\r' && len(rest) > 0 && rest[0] == '\n' {
					rest = rest[1:]
				}
				se.buf = append([]byte(nil), rest...)
				return line, nil
			}
		}
		if se.s.IdleTimeout > 0 {
			se.c.SetReadDeadline(time.Now().Add(se.s.IdleTimeout))
		}
		tmp := make([]byte, 512)
		n, err := se.r.Read(tmp)
		if n > 0 {
			se.buf = append(se.buf, stripIAC(tmp[:n])...)
		}
		if err != nil {
			if len(se.buf) > 0 && n == 0 {
				line := string(se.buf)
				se.buf = nil
				return line, nil
			}
			return "", err
		}
	}
}

func (s *Server) handle(c net.Conn) {
	defer c.Close()
	se := &session{c: c, r: bufio.NewReader(c), s: s}
	actor := "telnet:" + hostOf(c.RemoteAddr())
	if s.Password != "" {
		se.write("Password: ")
		pw, err := se.readLine()
		if err != nil || strings.TrimSpace(pw) != s.Password {
			se.write("Access denied.\r\n")
			return
		}
	}
	se.write(banner)
	for {
		se.write(command.FormatSlots(s.Engine.Slots()) + "\r\n\r\n")
		se.write("[L] Load  [E] Eject  [B] Browse library  [S] Status  [H] Help  [Q] Quit\r\n> ")
		line, err := se.readLine()
		if err != nil {
			return
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		up := strings.ToUpper(line)
		switch up {
		case "L":
			if quit := s.interactiveLoad(se, actor); quit {
				return
			}
			continue
		case "E":
			se.write("Slot number or name: ")
			sl, err := se.readLine()
			if err != nil {
				return
			}
			res := command.Run(s.Engine, "EJECT "+strings.TrimSpace(sl), actor)
			se.write(res.Output + "\r\n")
			continue
		case "Q":
			se.write("Bye.\r\n")
			return
		}
		res := command.Run(s.Engine, line, actor)
		se.write(res.Output + "\r\n")
		if res.Quit {
			return
		}
	}
}

func (s *Server) interactiveLoad(se *session, actor string) bool {
	se.write("Slot number or name: ")
	sl, err := se.readLine()
	if err != nil {
		return true
	}
	se.write(command.FormatLibrary(s.Engine.LibraryList()) + "\r\n")
	se.write("Image number, path, or 0 to cancel: ")
	img, err := se.readLine()
	if err != nil {
		return true
	}
	img = strings.TrimSpace(img)
	if img == "0" || img == "" {
		se.write("Cancelled.\r\n")
		return false
	}
	res := command.Run(s.Engine, "LOAD "+strings.TrimSpace(sl)+" "+img, actor)
	se.write(res.Output + "\r\n")
	return false
}

func hostOf(a net.Addr) string {
	if h, _, err := net.SplitHostPort(a.String()); err == nil {
		return h
	}
	return a.String()
}

var _ = fmt.Sprintf
