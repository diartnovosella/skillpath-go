package web_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	skillpath "github.com/diartnovosella2/skillpath-go"
	"github.com/diartnovosella2/skillpath-go/internal/agent"
	"github.com/diartnovosella2/skillpath-go/internal/goal"
	"github.com/diartnovosella2/skillpath-go/internal/graph"
	"github.com/diartnovosella2/skillpath-go/internal/service"
	"github.com/diartnovosella2/skillpath-go/internal/store"
	"github.com/diartnovosella2/skillpath-go/internal/web"
)

type app struct {
	t   *testing.T
	h   http.Handler
	svc *service.Service
}

// newApp wires the real stack with no LLM (every agent call falls back).
func newApp(t *testing.T) *app {
	t.Helper()
	g, err := graph.Load(bytes.NewReader(skillpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	goals, err := goal.Default(g)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.OpenFile(filepath.Join(t.TempDir(), "data.json"))
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := service.New(st, g, goals, agent.New(nil, g, goals, agent.WithLogger(quiet)))
	srv, err := web.New(svc, web.Config{Model: "test-model"}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	return &app{t: t, h: srv.Handler(), svc: svc}
}

func (a *app) get(path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func (a *app) post(path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

// draft creates a profile through the UI and returns its id.
func (a *app) draft() string {
	a.t.Helper()
	rec := a.post("/profiles/draft", url.Values{
		"name": {"Sam"},
		"bio":  {"10 years of PHP and Laravel, MySQL and Docker."},
		"goal": {"Become a Go backend developer"},
	})
	if rec.Code != http.StatusSeeOther {
		a.t.Fatalf("draft: status %d, body %s", rec.Code, rec.Body)
	}
	loc := rec.Header().Get("Location")
	id := strings.TrimPrefix(strings.Split(loc, "?")[0], "/profiles/")
	if id == "" || strings.Contains(id, "/") {
		a.t.Fatalf("draft redirected to %q", loc)
	}
	return id
}

func TestPagesRender(t *testing.T) {
	a := newApp(t)
	id := a.draft()
	tests := []struct {
		path string
		want []string
	}{
		{"/", []string{"Describe yourself", "Sam", "AI off (no API key)"}},
		{"/profiles/" + id + "?notice=drafted", []string{"Profile drafted", "Rule-based fallback: no ANTHROPIC_API_KEY set", "Laravel", "Role: Go backend developer"}},
		{"/profiles/" + id + "/gap", []string{"Missing for: Role: Go backend developer", "Golang", "Remove from gap"}},
		{"/profiles/" + id + "/path", []string{"Route to:", "Next: Golang", "Mark done", "Next up: Golang"}},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			rec := a.get(tt.path)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			for _, want := range tt.want {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("page lacks %q", want)
				}
			}
		})
	}
}

func TestProgressAndReplanFlow(t *testing.T) {
	a := newApp(t)
	id := a.draft()
	golang := "52"

	rec := a.post("/profiles/"+id+"/path/"+golang+"/done", nil)
	if rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Location"), "done=52") {
		t.Fatalf("mark done: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	body := a.get(rec.Header().Get("Location")).Body.String()
	if !strings.Contains(body, "Step done: Golang is now advanced") || !strings.Contains(body, "1 of") {
		t.Errorf("path page after completion lacks the progress check:\n%s", body)
	}

	rec = a.post("/profiles/"+id+"/goal", url.Values{"kind": {"stack"}, "skill_id": {"88"}}) // Kubernetes
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.Contains(loc, "/gap?changed=1") {
		t.Fatalf("set goal: %d %q", rec.Code, loc)
	}
	body = a.get(loc).Body.String()
	for _, want := range []string{"Your path changed", "You changed your goal", "Completed steps kept", "Kubernetes"} {
		if !strings.Contains(body, want) {
			t.Errorf("change summary lacks %q", want)
		}
	}
}

func TestValidationErrorsRedirectWithMessage(t *testing.T) {
	a := newApp(t)
	id := a.draft()
	rec := a.post("/profiles/"+id+"/skills", url.Values{"skill_id": {"999999"}, "level": {"beginner"}})
	loc := rec.Header().Get("Location")
	if rec.Code != http.StatusSeeOther || !strings.Contains(loc, "error=") {
		t.Fatalf("invalid skill: %d %q", rec.Code, loc)
	}
	if body := a.get(loc).Body.String(); !strings.Contains(body, "unknown skill 999999") {
		t.Errorf("error message not shown")
	}
}

func TestNotFound(t *testing.T) {
	a := newApp(t)
	for _, path := range []string{"/profiles/nope", "/profiles/nope/gap", "/profiles/nope/path", "/api/profiles/nope", "/missing"} {
		if rec := a.get(path); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, rec.Code)
		}
	}
}

func TestForceFailToggle(t *testing.T) {
	a := newApp(t)
	tests := []struct {
		name, on, back, wantLoc string
		wantForced              bool
	}{
		{"turn on", "1", "/profiles/x/path", "/profiles/x/path", true},
		{"turn off", "0", "/", "/", false},
		{"no open redirect", "1", "//evil.example", "/", true},
		{"no absolute redirect", "0", "https://evil.example", "/", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := a.post("/llm/force-fail", url.Values{"on": {tt.on}, "back": {tt.back}})
			if loc := rec.Header().Get("Location"); loc != tt.wantLoc {
				t.Errorf("Location = %q, want %q", loc, tt.wantLoc)
			}
			if a.svc.Agent().ForceFail() != tt.wantForced {
				t.Errorf("ForceFail = %v", a.svc.Agent().ForceFail())
			}
		})
	}
}

func TestCrossOriginPostIsRejected(t *testing.T) {
	a := newApp(t)
	req := httptest.NewRequest(http.MethodPost, "/profiles", strings.NewReader("name=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST = %d, want 403", rec.Code)
	}
}

func TestAPI(t *testing.T) {
	a := newApp(t)
	id := a.draft()

	rec := a.get("/api/profiles/" + id)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("api profile: %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	var got struct {
		Name     string `json:"name"`
		Gap      []any  `json:"gap"`
		Progress struct {
			Total int `json:"total"`
		} `json:"progress"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "Sam" || len(got.Gap) == 0 || got.Progress.Total == 0 {
		t.Fatalf("api profile = %+v", got)
	}

	var skills []graph.Skill
	if err := json.Unmarshal(a.get("/api/skills").Body.Bytes(), &skills); err != nil || len(skills) != 100 {
		t.Fatalf("api skills: %d, %v", len(skills), err)
	}
	if rec := a.get("/api/roles"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "go-backend") {
		t.Fatalf("api roles: %d", rec.Code)
	}
}

func TestStaticAndHealth(t *testing.T) {
	a := newApp(t)
	if rec := a.get("/static/style.css"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), ".route") {
		t.Fatalf("style.css: %d", rec.Code)
	}
	if rec := a.get("/healthz"); rec.Code != http.StatusOK {
		t.Fatalf("healthz: %d", rec.Code)
	}
}
