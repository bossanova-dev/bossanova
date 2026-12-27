// Package signin runs an agent's own sign-in program out of sight, and reads
// from its screen what a person has to do.
package signin

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/creack/pty/v2"
)

const (
	// The screen is wide enough that a program never breaks a link in two.
	columns, rows = 1000, 50
	// quiet is how long a screen stays the same before it counts as drawn.
	quiet = 400 * time.Millisecond
	// typingPause keeps a program from reading Enter as part of a paste.
	typingPause = 150 * time.Millisecond
	drawPause   = 40 * time.Millisecond
	stepTimeout = 2 * time.Second
	stopTimeout = 2 * time.Second
	// shortest is the least that is worth hiding when the screen repeats it.
	shortest = 4
)

// Program is a sign-in program and its screen.
type Program struct {
	cmd  *exec.Cmd
	tty  *os.File
	done chan struct{}
	err  error

	mu        sync.Mutex
	screen    *cvt.Emulator
	changedAt time.Time
	// typed is what the person gave, which a view never shows.
	typed []string
}

// Start runs cmd.
func Start(cmd *exec.Cmd) (*Program, error) {
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: rows, Cols: columns})
	if err != nil {
		return nil, err
	}
	p := &Program{cmd: cmd, tty: tty, done: make(chan struct{}), screen: cvt.NewEmulator(columns, rows), changedAt: time.Now()}
	go p.reply()
	go p.read()
	return p, nil
}

func (p *Program) read() {
	buf := make([]byte, 4096)
	for {
		n, err := p.tty.Read(buf)
		p.mu.Lock()
		if n > 0 {
			_, _ = p.screen.Write(buf[:n])
			p.changedAt = time.Now()
		}
		p.mu.Unlock()
		if err != nil {
			break
		}
	}
	p.err = p.cmd.Wait()
	close(p.done)
}

// reply passes on the keys sent to the screen, and its answers to what the
// program asks of a terminal.
func (p *Program) reply() {
	buf := make([]byte, 256)
	for {
		n, err := p.screen.Read(buf)
		if n > 0 {
			_, _ = p.tty.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// Done is closed when the program has ended.
func (p *Program) Done() <-chan struct{} { return p.done }

// Err is why the program failed, once it is done.
func (p *Program) Err() error {
	if p.err == nil {
		return nil
	}
	if said := p.View().Last(); said != "" {
		return fmt.Errorf("%s", said)
	}
	return p.err
}

// Close stops the program.
func (p *Program) Close() {
	_ = p.tty.Close()
	select {
	case <-p.done:
	case <-time.After(stopTimeout):
		_ = p.cmd.Process.Kill()
		<-p.done
	}
	_ = p.screen.Close()
}

// View reads the screen as it is now.
func (p *Program) View() View {
	p.mu.Lock()
	defer p.mu.Unlock()
	text := p.screen.String()
	for _, secret := range p.typed {
		text = strings.ReplaceAll(text, secret, "…")
	}
	return read(text)
}

// Settled waits until the program has drawn something and paused, or ended.
func (p *Program) Settled(stop <-chan struct{}) View {
	return p.wait(stop, 0, func(v View) bool { return !v.isEmpty() })
}

// Changed waits until the screen asks for something else than old, or the
// program ends. limit, unless it is zero, bounds the wait.
func (p *Program) Changed(stop <-chan struct{}, old View, limit time.Duration) View {
	return p.wait(stop, limit, func(v View) bool { return !v.isEmpty() && !v.Same(old) })
}

func (p *Program) wait(stop <-chan struct{}, limit time.Duration, isReady func(View) bool) View {
	started := time.Now()
	tick := time.NewTicker(quiet / 4)
	defer tick.Stop()
	for {
		select {
		case <-p.done:
			return p.View()
		case <-stop:
			return p.View()
		case <-tick.C:
		}
		p.mu.Lock()
		still := time.Since(p.changedAt)
		p.mu.Unlock()
		// A program that never stops drawing, such as a spinner, is read anyway.
		v := p.View()
		if isReady(v) && (still >= quiet || p.steady(v)) {
			return v
		}
		if limit > 0 && time.Since(started) >= limit {
			return v
		}
	}
}

// steady reports whether the screen still asks for the same after a pause.
func (p *Program) steady(v View) bool {
	time.Sleep(quiet)
	return p.View().Same(v)
}

// Type enters text and presses Enter.
func (p *Program) Type(text string) {
	if len(text) >= shortest {
		p.mu.Lock()
		p.typed = append(p.typed, text)
		p.mu.Unlock()
	}
	p.send(func() { p.screen.SendText(text) })
	time.Sleep(typingPause)
	p.Enter()
}

// Enter presses Enter.
func (p *Program) Enter() { p.send(func() { p.screen.SendKey(uv.KeyPressEvent{Code: uv.KeyEnter}) }) }

// send runs a send that waits until the program has read it.
func (p *Program) send(keys func()) {
	select {
	case <-p.done:
	default:
		keys()
	}
}

// Choose moves to the option called name and picks it. It reports false when
// the program never highlights that option.
func (p *Program) Choose(name string) bool {
	seen := map[string]bool{}
	for {
		at := p.highlighted()
		if isSameOption(at, name) {
			p.Enter()
			return true
		}
		if at == "" || seen[at] {
			return false
		}
		seen[at] = true
		p.send(func() { p.screen.SendKey(uv.KeyPressEvent{Code: uv.KeyDown}) })
		for end := time.Now().Add(stepTimeout); p.highlighted() == at && time.Now().Before(end); {
		}
	}
}

// highlighted is the current option once the menu has finished drawing it.
func (p *Program) highlighted() string {
	last := ""
	for end := time.Now().Add(stepTimeout); time.Now().Before(end); {
		at := p.View().Highlighted()
		if at != "" && at == last {
			return at
		}
		last = at
		time.Sleep(drawPause)
	}
	return ""
}

// isSameOption allows for the hint some menus add to the highlighted option.
func isSameOption(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+" (") || strings.HasPrefix(b, a+" (")
}

// Return delivers the address a browser on another device ended on, when text
// is one. Such a sign-in ends on a page this computer serves, which only this
// computer can open. It reports false when text is not that address.
func (v View) Return(text string) (isAddress bool, err error) {
	want := v.returnAddress()
	got, parseErr := url.Parse(strings.TrimSpace(text))
	if want == nil || parseErr != nil || got.Scheme != want.Scheme || got.Host != want.Host || got.Path != want.Path || got.RawQuery == "" {
		return false, nil
	}
	client := http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(got.String())
	if err != nil {
		return true, fmt.Errorf("the sign-in is no longer waiting for that address")
	}
	return true, resp.Body.Close()
}
