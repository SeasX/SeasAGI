package ctxeval

import (
	"fmt"
	"strings"

	"github.com/SeasAGI/SeasAGI-Client/internal/ctxcompact"
)

// BaselineOptions are the compaction settings the baseline report is
// computed with: a tight budget so every fixture session actually
// compacts. Production defaults are far looser; the baseline measures
// behaviour under pressure, which is where retention matters.
func BaselineOptions() ctxcompact.Options {
	return ctxcompact.Options{
		Enabled:             true,
		MaxTokens:           900,
		UserBudget:          500,
		AssistantToolBudget: 350,
		KeepRecent:          2,
	}
}

// filler pads a message to roughly n characters with neutral session text,
// the way real tool output and discussion pad a coding session.
func filler(seed string, n int) string {
	base := "We walked through the module layout again, checked the call sites one by one, " +
		"compared the behaviour with the previous build, and wrote down what still looked off. " +
		"Nothing in this part changes the plan; it is the ordinary middle of a working session (" + seed + "). "
	var b strings.Builder
	for b.Len() < n {
		b.WriteString(base)
	}
	return b.String()[:n]
}

func msg(role, content string) map[string]any {
	return map[string]any{"role": role, "content": content}
}

// BuiltinSamples returns the 24 fixture sessions: 8 debugging, 8 feature
// implementation, 8 config/migration sessions. They are synthetic but
// shaped like real coding-agent sessions — a system prompt, alternating
// turns with bulky middle history, key facts planted in the older turns,
// and a live request at the end that compaction must never touch.
func BuiltinSamples() []Sample {
	var out []Sample
	out = append(out, debugSamples()...)
	out = append(out, featureSamples()...)
	out = append(out, migrationSamples()...)
	return out
}

func debugSamples() []Sample {
	projects := []string{"ledgerline", "cartwright", "noteferry", "pulsemeter", "draftdock", "signalfarm", "loopgarden", "ticketharbor"}
	var out []Sample
	for i, p := range projects {
		facts := []string{
			fmt.Sprintf("the failing test is Test%sSettlesCase%d", strings.Title(p), i+1),
			fmt.Sprintf("the regression came from commit %s%d", "a1b2c", i),
			fmt.Sprintf("staging for %s runs on port %d", p, 5500+i*17),
			fmt.Sprintf("the error code in production is E_LEDGER_%d", 4100+i),
		}
		msgs := []map[string]any{
			msg("system", "You are a coding agent working on the "+p+" repository. Be precise and keep changes small."),
			msg("user", filler("how the night went", 320)+" The settlement job broke overnight. "+facts[0]+" and I need it fixed today. "+filler("what I already tried", 320)),
			msg("assistant", filler("initial triage", 700)),
			msg("user", filler("bisect notes", 320)+" Bisecting points at one change: "+facts[1]+". The logs also show "+facts[3]+" twice an hour. "+filler("log excerpts discussion", 320)),
			msg("assistant", filler("reading the diff and the surrounding code", 900)),
			msg("user", filler("environment notes", 320)+" One more thing before you start: "+facts[2]+", not the default port. "+filler("access notes", 320)),
			msg("assistant", filler("forming a hypothesis and checking the ledger invariants", 900)),
			msg("user", filler("extra background on how the job is scheduled", 800)),
			msg("assistant", filler("narrowing the fault to one code path", 800)),
			msg("user", "Go ahead and patch it, then run the settlement tests."),
		}
		out = append(out, Sample{ID: fmt.Sprintf("debug-%02d", i+1), Scenario: "debugging", Messages: msgs, KeyFacts: facts})
	}
	return out
}

func featureSamples() []Sample {
	areas := []string{"export", "webhook", "billing", "search", "import", "notify", "audit", "report"}
	var out []Sample
	for i, a := range areas {
		facts := []string{
			fmt.Sprintf("the new %s endpoint must answer within %d ms at p95", a, 120+i*15),
			fmt.Sprintf("we decided the %s payload keeps amounts as integer micro-USD", a),
			fmt.Sprintf("the feature flag is named %s_v2_enabled", a),
			fmt.Sprintf("the design doc lives at docs/%s-design-v%d.md", a, i+2),
		}
		msgs := []map[string]any{
			msg("system", "You are a coding agent. Follow the repository conventions and update tests with code."),
			msg("user", filler("product background", 320)+" We are adding the "+a+" feature. Hard requirement: "+facts[0]+". "+filler("market context", 320)),
			msg("assistant", filler("surveying the existing handlers", 800)),
			msg("user", filler("money discussion history", 320)+" Money handling is settled: "+facts[1]+". Do not use floats anywhere in the new code. "+filler("prior incidents", 320)),
			msg("assistant", filler("drafting the handler skeleton", 900)),
			msg("user", filler("rollout constraints", 320)+" Gate it please: "+facts[2]+", default off. And the background is in "+facts[3]+". "+filler("stakeholder notes", 320)),
			msg("assistant", filler("wiring the flag and the routes", 900)),
			msg("user", filler("more product context that does not change the spec", 800)),
			msg("assistant", filler("writing the first tests", 800)),
			msg("user", "Now write the implementation."),
		}
		out = append(out, Sample{ID: fmt.Sprintf("feature-%02d", i+1), Scenario: "feature", Messages: msgs, KeyFacts: facts})
	}
	return out
}

func migrationSamples() []Sample {
	stacks := []string{"postgres", "redis", "kafka", "sqlite", "nginx", "systemd", "docker", "tailscale"}
	var out []Sample
	for i, s := range stacks {
		facts := []string{
			fmt.Sprintf("the %s migration window is Sunday %02d:00 UTC", s, i+1),
			fmt.Sprintf("rollback for %s is snapshot %s-%d, kept for 14 days", s, "snap", 700+i),
			fmt.Sprintf("the %s data directory moves to /srv/data/%s", s, s),
			fmt.Sprintf("downtime budget for the %s move is %d minutes, hard cap", s, 20+i*5),
		}
		msgs := []map[string]any{
			msg("system", "You are a coding agent helping with an infrastructure migration. Prefer reversible steps."),
			msg("user", filler("migration motives", 320)+" We are migrating "+s+" this weekend. "+facts[0]+". "+filler("scheduling discussion", 320)),
			msg("assistant", filler("inventory of current configuration", 800)),
			msg("user", filler("risk review", 320)+" Safety net: "+facts[1]+". "+filler("past rollback stories", 320)),
			msg("assistant", filler("checking versions and disk headroom", 900)),
			msg("user", filler("path inventory", 320)+" Paths change too: "+facts[2]+". And remember "+facts[3]+". "+filler("disk layout notes", 320)),
			msg("assistant", filler("drafting the runbook steps", 900)),
			msg("user", filler("war stories from the last migration, for context", 800)),
			msg("assistant", filler("rehearsing the cutover on the spare node", 800)),
			msg("user", "Write the final runbook now."),
		}
		out = append(out, Sample{ID: fmt.Sprintf("migration-%02d", i+1), Scenario: "migration", Messages: msgs, KeyFacts: facts})
	}
	return out
}
