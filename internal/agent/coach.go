package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/diartnovosella2/skillpath-go/internal/llm"
	"github.com/diartnovosella2/skillpath-go/internal/planner"
	"github.com/diartnovosella2/skillpath-go/internal/profile"
)

const maxNoteRunes = 700

const coachSystem = `You are a concise learning coach inside a learning-path tool.
Write 2 or 3 short sentences (at most 70 words) of practical advice for the learner's next step.
Build on skills they already have and name one concrete first exercise. Plain text, no lists, no markdown, no greeting.`

// Coach writes a short note for the step the learner works on next.
func (a *Agent) Coach(ctx context.Context, p profile.Profile, step planner.Step) profile.Note {
	prompt := fmt.Sprintf(`Goal: %s
Years of experience: %d
Skills they have: %s
Next step: learn %s from %s to %s (about %d hours). Why it is in the path: %s.%s`,
		a.goalText(p), p.YearsExperience, a.knownSkills(p),
		step.Name, step.From, step.To, step.Hours, step.Reason, a.prereqText(p, step))

	text, err := a.complete(ctx, llm.Request{System: coachSystem, Prompt: prompt, MaxTokens: 4000})
	if err == nil {
		if text, err = cleanText(text, maxNoteRunes); err == nil {
			return llmNote(text)
		}
	}
	return a.fallback("coach", err, a.ruleCoach(p, step))
}

// ruleCoach is the template note used when the LLM is unavailable.
func (a *Agent) ruleCoach(p profile.Profile, step planner.Step) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Next up: %s, from %s to %s (about %d h). ", step.Name, step.From, step.To, step.Hours)
	ancestors := a.graph.Ancestors(step.SkillID)
	have := planner.Effective(a.graph, p.Levels())
	switch {
	case len(ancestors) > 0 && have[ancestors[len(ancestors)-1].ID] >= planner.Beginner:
		fmt.Fprintf(&sb, "It builds on %s, which you already know, so focus on what is different. ", ancestors[len(ancestors)-1].Name)
	case len(ancestors) == 0:
		sb.WriteString("It is a foundation for later steps: work through the official docs or tour first. ")
	}
	if step.Reason == planner.ReasonPrereq {
		sb.WriteString("You need it before the skills that come after it in your path. ")
	}
	sb.WriteString("Finish with one small project that uses it, then mark the step done.")
	return sb.String()
}

const explainSystem = `You explain changes to a learner's path inside a learning-path tool.
In 2 or 3 short sentences (at most 60 words) say what changed, why it follows from the cause, and what to do next.
Mention that completed steps are kept when that is true. Plain text, no lists, no markdown.`

// ExplainChange describes what a replan changed and what to do next.
func (a *Agent) ExplainChange(ctx context.Context, p profile.Profile, cause string, d planner.Diff) profile.Note {
	prompt := fmt.Sprintf(`Cause: %s
Goal: %s
Steps added: %s
Steps removed: %s
Unchanged open steps: %d. Completed steps kept: %d.
Next step before: %s. Next step now: %s.`,
		cause, a.goalText(p), stepNames(d.Added), stepNames(d.Removed), d.Kept, d.KeptDone,
		stepLabel(d.PrevNext), stepLabel(d.Next))

	text, err := a.complete(ctx, llm.Request{System: explainSystem, Prompt: prompt, MaxTokens: 4000})
	if err == nil {
		if text, err = cleanText(text, maxNoteRunes); err == nil {
			return llmNote(text)
		}
	}
	return a.fallback("explain_change", err, RuleExplain(d))
}

// RuleExplain is the template explanation of a path change. The cause is
// shown next to it, so it is not repeated here.
func RuleExplain(d planner.Diff) string {
	var parts []string
	if len(d.Added) > 0 {
		parts = append(parts, "Added: "+stepNames(d.Added)+".")
	}
	if len(d.Removed) > 0 {
		parts = append(parts, "Removed: "+stepNames(d.Removed)+".")
	}
	if len(d.Added) == 0 && len(d.Removed) == 0 {
		parts = append(parts, "No steps were added or removed.")
	}
	if d.KeptDone > 0 {
		parts = append(parts, fmt.Sprintf("Your %d completed step(s) are kept.", d.KeptDone))
	}
	switch {
	case d.Next == nil:
		parts = append(parts, "Nothing left to learn for this goal.")
	case d.NextChanged() && d.PrevNext != nil:
		parts = append(parts, fmt.Sprintf("Next step is now %s, was %s.", d.Next.Name, d.PrevNext.Name))
	case d.NextChanged():
		parts = append(parts, fmt.Sprintf("Next step is now %s.", d.Next.Name))
	default:
		parts = append(parts, "Next step is still "+d.Next.Name+".")
	}
	return strings.Join(parts, " ")
}

func (a *Agent) goalText(p profile.Profile) string {
	if p.Goal == nil {
		return "none"
	}
	return a.goals.Describe(*p.Goal)
}

func (a *Agent) knownSkills(p profile.Profile) string {
	if len(p.Skills) == 0 {
		return "none listed"
	}
	parts := make([]string, 0, len(p.Skills))
	for _, s := range p.Skills {
		parts = append(parts, fmt.Sprintf("%s (%s)", a.graph.Name(s.SkillID), s.Level))
	}
	return strings.Join(parts, ", ")
}

func (a *Agent) prereqText(p profile.Profile, step planner.Step) string {
	anc := a.graph.Ancestors(step.SkillID)
	if len(anc) == 0 {
		return ""
	}
	parent := anc[len(anc)-1]
	have := planner.Effective(a.graph, p.Levels())
	return fmt.Sprintf(" Its prerequisite is %s (learner level: %s).", parent.Name, have[parent.ID])
}

func stepNames(steps []planner.Step) string {
	if len(steps) == 0 {
		return "none"
	}
	names := make([]string, 0, len(steps))
	for _, s := range steps {
		names = append(names, s.Name)
	}
	return strings.Join(names, ", ")
}

func stepLabel(s *planner.Step) string {
	if s == nil {
		return "none"
	}
	return fmt.Sprintf("%s (to %s)", s.Name, s.To)
}
