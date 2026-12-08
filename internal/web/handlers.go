package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/diartnovosella2/skillpath-go/internal/goal"
	"github.com/diartnovosella2/skillpath-go/internal/graph"
	"github.com/diartnovosella2/skillpath-go/internal/planner"
	"github.com/diartnovosella2/skillpath-go/internal/profile"
)

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	list, err := s.svc.List(r.Context())
	if err != nil {
		s.fail(w, r, err)
		return
	}
	s.render(w, http.StatusOK, "home", s.newPage(r, "Skillpath", "", nil, list))
}

func (s *Server) createProfile(w http.ResponseWriter, r *http.Request) {
	years, _ := strconv.Atoi(r.FormValue("years"))
	p, err := s.svc.Create(r.Context(), r.FormValue("name"), years)
	if err != nil {
		s.afterMutation(w, r, "/", profile.Profile{}, p, err)
		return
	}
	redirect(w, r, "/profiles/"+p.ID, nil)
}

func (s *Server) draftProfile(w http.ResponseWriter, r *http.Request) {
	p, err := s.svc.CreateFromBio(r.Context(), r.FormValue("name"), r.FormValue("bio"), r.FormValue("goal"))
	if err != nil {
		s.afterMutation(w, r, "/", profile.Profile{}, p, err)
		return
	}
	redirect(w, r, "/profiles/"+p.ID, url.Values{"notice": {"drafted"}})
}

// load fetches the profile named in the URL, or writes an error page.
func (s *Server) load(w http.ResponseWriter, r *http.Request) (profile.Profile, bool) {
	p, err := s.svc.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		s.fail(w, r, err)
		return profile.Profile{}, false
	}
	return p, true
}

type profileView struct {
	Skills []graph.Skill // all skills, for the pickers
	Roles  []goal.Role
}

func (s *Server) profilePage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	data := profileView{Skills: s.svc.Graph().All(), Roles: s.svc.Goals().Roles()}
	s.render(w, http.StatusOK, "profile", s.newPage(r, p.Name, "profile", &p, data))
}

// mutation loads the current profile (to detect a new path change), runs
// do and redirects to the page under the profile.
func (s *Server) mutation(w http.ResponseWriter, r *http.Request, sub string, do func(id string) (profile.Profile, error)) {
	before, ok := s.load(w, r)
	if !ok {
		return
	}
	after, err := do(before.ID)
	s.afterMutation(w, r, "/profiles/"+before.ID+sub, before, after, err)
}

func (s *Server) updateDetails(w http.ResponseWriter, r *http.Request) {
	years, err := strconv.Atoi(r.FormValue("years"))
	if err != nil {
		years = -1 // rejected by the service with a clear message
	}
	s.mutation(w, r, "", func(id string) (profile.Profile, error) {
		return s.svc.UpdateDetails(r.Context(), id, r.FormValue("name"), years)
	})
}

func (s *Server) setSkill(w http.ResponseWriter, r *http.Request) {
	skillID := s.skillFromForm(r)
	level, _ := planner.ParseLevel(r.FormValue("level"))
	years, _ := strconv.Atoi(r.FormValue("years"))
	s.mutation(w, r, "", func(id string) (profile.Profile, error) {
		return s.svc.SetSkill(r.Context(), id, skillID, level, years)
	})
}

func (s *Server) removeSkill(w http.ResponseWriter, r *http.Request) {
	skillID, _ := strconv.Atoi(r.PathValue("skill"))
	s.mutation(w, r, "", func(id string) (profile.Profile, error) {
		return s.svc.RemoveSkill(r.Context(), id, skillID)
	})
}

func (s *Server) setGoal(w http.ResponseWriter, r *http.Request) {
	g := goal.Goal{Kind: goal.Kind(r.FormValue("kind"))}
	switch g.Kind {
	case goal.KindRole:
		g.RoleID = r.FormValue("role_id")
	case goal.KindStack:
		g.SkillID = s.skillFromForm(r)
	case goal.KindProject:
		g.Text = r.FormValue("text")
	}
	s.mutation(w, r, "/gap", func(id string) (profile.Profile, error) {
		return s.svc.SetGoal(r.Context(), id, g)
	})
}

type gapView struct {
	Gap     []planner.GapItem
	Added   []int
	Removed []int
	Skills  []graph.Skill
}

func (s *Server) gapPage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	data := gapView{Gap: s.svc.Gap(p), Added: p.Adjust.Added, Removed: p.Adjust.Removed, Skills: s.svc.Graph().All()}
	s.render(w, http.StatusOK, "gap", s.newPage(r, p.Name+": gap", "gap", &p, data))
}

func (s *Server) addToGap(w http.ResponseWriter, r *http.Request) {
	skillID := s.skillFromForm(r)
	s.mutation(w, r, "/gap", func(id string) (profile.Profile, error) {
		return s.svc.AddToGap(r.Context(), id, skillID)
	})
}

func (s *Server) removeFromGap(w http.ResponseWriter, r *http.Request) {
	skillID, _ := strconv.Atoi(r.PathValue("skill"))
	s.mutation(w, r, "/gap", func(id string) (profile.Profile, error) {
		return s.svc.RemoveFromGap(r.Context(), id, skillID)
	})
}

func (s *Server) restoreGap(w http.ResponseWriter, r *http.Request) {
	skillID, _ := strconv.Atoi(r.PathValue("skill"))
	s.mutation(w, r, "/gap", func(id string) (profile.Profile, error) {
		return s.svc.RestoreGap(r.Context(), id, skillID)
	})
}

type pathView struct {
	Path     planner.Path
	Progress planner.Progress
	Next     *planner.Step
	Done     *planner.Step // the step just completed, if any
}

func (s *Server) pathPage(w http.ResponseWriter, r *http.Request) {
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	data := pathView{Path: p.Path, Progress: p.Path.Progress()}
	if next, ok := p.Path.Next(); ok {
		data.Next = &next
	}
	if doneID, err := strconv.Atoi(r.URL.Query().Get("done")); err == nil {
		for _, st := range p.Path {
			if st.SkillID == doneID && st.Status == planner.Done {
				data.Done = &st
			}
		}
	}
	s.render(w, http.StatusOK, "path", s.newPage(r, p.Name+": path", "path", &p, data))
}

func (s *Server) completeStep(w http.ResponseWriter, r *http.Request) {
	skillID, _ := strconv.Atoi(r.PathValue("skill"))
	p, ok := s.load(w, r)
	if !ok {
		return
	}
	_, err := s.svc.CompleteStep(r.Context(), p.ID, skillID)
	if err != nil {
		s.afterMutation(w, r, "/profiles/"+p.ID+"/path", p, p, err)
		return
	}
	redirect(w, r, "/profiles/"+p.ID+"/path", url.Values{"done": {strconv.Itoa(skillID)}})
}

func (s *Server) toggleForceFail(w http.ResponseWriter, r *http.Request) {
	s.svc.Agent().SetForceFail(r.FormValue("on") == "1")
	back := r.FormValue("back")
	if !strings.HasPrefix(back, "/") || strings.HasPrefix(back, "//") {
		back = "/" // only local paths, never an open redirect
	}
	redirect(w, r, back, nil)
}

// skillFromForm reads a skill from "skill_id", or by name from "skill".
func (s *Server) skillFromForm(r *http.Request) int {
	if id, err := strconv.Atoi(r.FormValue("skill_id")); err == nil {
		return id
	}
	if sk, ok := s.svc.Graph().ByName(r.FormValue("skill")); ok {
		return sk.ID
	}
	return 0
}
