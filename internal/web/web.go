// Package web serves the skillpath UI: server-rendered HTML pages built with
// html/template, plus a small read-only JSON API under /api.
package web

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/diartnovosella2/skillpath-go/internal/goal"
	"github.com/diartnovosella2/skillpath-go/internal/planner"
	"github.com/diartnovosella2/skillpath-go/internal/profile"
	"github.com/diartnovosella2/skillpath-go/internal/service"
	"github.com/diartnovosella2/skillpath-go/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// Config holds what the UI shows about the setup.
type Config struct {
	Model string // LLM model id, shown in the header
}

// Server renders the UI. Create it with New.
type Server struct {
	svc   *service.Service
	cfg   Config
	log   *slog.Logger
	pages map[string]*template.Template
}

// New parses the templates and returns a server.
func New(svc *service.Service, cfg Config, log *slog.Logger) (*Server, error) {
	s := &Server{svc: svc, cfg: cfg, log: log, pages: map[string]*template.Template{}}
	funcs := s.funcs()
	for _, page := range []string{"home", "profile", "gap", "path", "error"} {
		t, err := template.New("layout.html").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/"+page+".html")
		if err != nil {
			return nil, fmt.Errorf("parse %s template: %w", page, err)
		}
		s.pages[page] = t
	}
	return s, nil
}

// Handler returns the HTTP handler with all routes and middleware.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	static, _ := fs.Sub(staticFS, "static")
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })

	mux.HandleFunc("GET /{$}", s.home)
	mux.HandleFunc("POST /profiles", s.createProfile)
	mux.HandleFunc("POST /profiles/draft", s.draftProfile)
	mux.HandleFunc("GET /profiles/{id}", s.profilePage)
	mux.HandleFunc("POST /profiles/{id}/details", s.updateDetails)
	mux.HandleFunc("POST /profiles/{id}/skills", s.setSkill)
	mux.HandleFunc("POST /profiles/{id}/skills/{skill}/remove", s.removeSkill)
	mux.HandleFunc("POST /profiles/{id}/goal", s.setGoal)
	mux.HandleFunc("GET /profiles/{id}/gap", s.gapPage)
	mux.HandleFunc("POST /profiles/{id}/gap/add", s.addToGap)
	mux.HandleFunc("POST /profiles/{id}/gap/{skill}/remove", s.removeFromGap)
	mux.HandleFunc("POST /profiles/{id}/gap/{skill}/restore", s.restoreGap)
	mux.HandleFunc("GET /profiles/{id}/path", s.pathPage)
	mux.HandleFunc("POST /profiles/{id}/path/{skill}/done", s.completeStep)
	mux.HandleFunc("POST /llm/force-fail", s.toggleForceFail)

	mux.HandleFunc("GET /api/skills", s.apiSkills)
	mux.HandleFunc("GET /api/roles", s.apiRoles)
	mux.HandleFunc("GET /api/profiles/{id}", s.apiProfile)

	// Reject cross-site form posts (Go 1.25+ CSRF protection).
	return s.logRequests(s.recoverPanics(http.NewCrossOriginProtection().Handler(mux)))
}

// llmStatus is shown in the header of every page.
type llmStatus struct {
	OK     bool
	Reason string
	Model  string
	Forced bool
}

// page is the data every template gets.
type page struct {
	Title   string
	Tab     string
	Path    string // current URL path, for "back" links
	LLM     llmStatus
	Profile *profile.Profile
	Error   string
	Notice  string
	Changed bool // the last request replanned the path
	Data    any
}

func (s *Server) newPage(r *http.Request, title, tab string, p *profile.Profile, data any) page {
	ok, reason := s.svc.Agent().Status()
	q := r.URL.Query()
	return page{
		Title:   title,
		Tab:     tab,
		Path:    r.URL.Path,
		LLM:     llmStatus{OK: ok, Reason: reason, Model: s.cfg.Model, Forced: s.svc.Agent().ForceFail()},
		Profile: p,
		Error:   q.Get("error"),
		Notice:  q.Get("notice"),
		Changed: q.Get("changed") == "1",
		Data:    data,
	}
}

func (s *Server) render(w http.ResponseWriter, status int, name string, data page) {
	t, ok := s.pages[name]
	if !ok {
		http.Error(w, "unknown page", http.StatusInternalServerError)
		return
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		s.log.Error("render template", "page", name, "err", err)
		http.Error(w, "could not render page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	buf.WriteTo(w)
}

// fail shows an error page for errors that are not the user's input.
func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	status, msg := http.StatusInternalServerError, "Something went wrong on our side. Try again."
	switch {
	case errors.Is(err, store.ErrNotFound):
		status, msg = http.StatusNotFound, "That profile does not exist. Pick one from the start page."
	case errors.Is(err, service.ErrInvalid):
		status, msg = http.StatusBadRequest, err.Error()
	default:
		s.log.Error("request failed", "path", r.URL.Path, "err", err)
	}
	s.render(w, status, "error", s.newPage(r, "Error", "", nil, msg))
}

// redirect sends the browser to target with optional query values.
func redirect(w http.ResponseWriter, r *http.Request, target string, q url.Values) {
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

// afterMutation redirects after a POST: validation errors go back to the
// page as a message, other errors show the error page.
func (s *Server) afterMutation(w http.ResponseWriter, r *http.Request, target string, before profile.Profile, after profile.Profile, err error) {
	if errors.Is(err, service.ErrInvalid) {
		msg := strings.TrimPrefix(err.Error(), service.ErrInvalid.Error()+": ")
		redirect(w, r, target, url.Values{"error": {msg}})
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	q := url.Values{}
	if after.LastChange != nil && (before.LastChange == nil || !after.LastChange.At.Equal(before.LastChange.At)) {
		q.Set("changed", "1")
	}
	redirect(w, r, target, q)
}

func (s *Server) funcs() template.FuncMap {
	g := s.svc.Graph()
	return template.FuncMap{
		"skillName": g.Name,
		"goalText": func(gl *goal.Goal) string {
			if gl == nil {
				return "No goal yet"
			}
			return s.svc.Goals().Describe(*gl)
		},
		"levels": func() []planner.Level { return planner.Levels },
		"isLLM":  func(n profile.Note) bool { return n.Source == profile.SourceLLM },
		"since": func(t time.Time) string {
			d := time.Since(t).Round(time.Second)
			switch {
			case d < time.Minute:
				return "just now"
			case d < time.Hour:
				return fmt.Sprintf("%d min ago", int(d.Minutes()))
			default:
				return t.Format("2 Jan 15:04")
			}
		},
		"inc": func(i int) int { return i + 1 },
	}
}
