package suggest

import (
	"strings"

	"github.com/smykla-skalski/klaudiush/pkg/config"
)

// GuardRulesData holds the opt-in guards that block on top of the validators.
type GuardRulesData struct {
	Protection      bool
	ProtectedPaths  []string
	MCPTrust        bool
	TrustedServers  []string
	TrustedSources  []string
	Checks          []EvidenceCheckData
	ToolPhaseChecks []string
}

// EvidenceCheckData is one check that must pass before the agent finishes.
type EvidenceCheckData struct {
	Name     string
	Commands []string
}

func collectGuards(cfg *config.Config) *GuardRulesData {
	data := &GuardRulesData{}

	if protection := cfg.Protection; protection.IsEnabled() {
		data.Protection = true

		data.ProtectedPaths = append([]string(nil), protection.GetPaths()...)
	}

	if trust := cfg.MCPTrust; trust.IsEnabled() {
		data.MCPTrust = true

		data.TrustedSources = append([]string(nil), trust.TrustedSources...)

		for _, server := range trust.Servers {
			if server != nil && server.Name != "" {
				data.TrustedServers = append(data.TrustedServers, server.Name)
			}
		}
	}

	if evidence := cfg.Evidence; evidence.IsEnabled() {
		for _, check := range evidence.Checks {
			if check != nil {
				data.Checks = append(data.Checks, EvidenceCheckData{
					Name:     check.Name,
					Commands: append([]string(nil), check.Commands...),
				})
			}
		}

		if phase := evidence.GetToolPhase(); phase.IsEnabled() {
			data.ToolPhaseChecks = append([]string(nil), phase.Requires...)
		}
	}

	return data
}

func describeMatch(match *config.RuleMatchConfig) string {
	if match == nil {
		return ""
	}

	var parts []string

	add := func(label string, values ...string) {
		var set []string

		for _, value := range values {
			if value != "" {
				set = append(set, value)
			}
		}

		if len(set) > 0 {
			parts = append(parts, label+" "+strings.Join(set, " or "))
		}
	}

	add("provider", match.Provider)
	add("tool", match.ToolType)
	add("event", match.EventType)
	add("repo", append([]string{match.RepoPattern}, match.RepoPatterns...)...)
	add("remote", match.Remote)
	add("branch", append([]string{match.BranchPattern}, match.BranchPatterns...)...)
	add("file", append([]string{match.FilePattern}, match.FilePatterns...)...)
	add("content", append([]string{match.ContentPattern}, match.ContentPatterns...)...)
	add("command", append([]string{match.CommandPattern}, match.CommandPatterns...)...)

	return strings.Join(parts, ", ")
}

func describeWhy(rule config.RuleConfig) string {
	if rule.Action != nil && rule.Action.Message != "" {
		return rule.Action.Message
	}

	return rule.Description
}

// inCode keeps configured strings from closing the code span they render in.
func inCode(values []string) []string {
	for i, value := range values {
		values[i] = strings.ReplaceAll(value, "`", "'")
	}

	return values
}

var lineBreaks = strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ")

// oneLine keeps a configured string from adding lines or comment markers to
// the generated file.
func oneLine(value string) string {
	value = strings.TrimSpace(lineBreaks.Replace(value))

	return strings.ReplaceAll(value, "<!--", "<! --")
}

func oneLines(values []string) []string {
	if values == nil {
		return nil
	}

	cleaned := make([]string, len(values))
	for i, value := range values {
		cleaned[i] = oneLine(value)
	}

	return cleaned
}

func sanitize(data *SuggestData) {
	if commit := data.Commit; commit != nil {
		commit.RequiredFlags = oneLines(commit.RequiredFlags)
		commit.ValidTypes = oneLines(commit.ValidTypes)
		commit.ForbiddenPatterns = oneLines(commit.ForbiddenPatterns)
	}

	if push := data.Push; push != nil {
		push.BlockedRemotes = oneLines(push.BlockedRemotes)
	}

	if branch := data.Branch; branch != nil {
		branch.ValidTypes = oneLines(branch.ValidTypes)
	}

	if pr := data.PR; pr != nil {
		pr.ValidTypes = oneLines(pr.ValidTypes)
		pr.ForbiddenPatterns = oneLines(pr.ForbiddenPatterns)
	}

	for i := range data.Rules {
		rule := &data.Rules[i]
		rule.Name = oneLine(rule.Name)
		rule.Validator = oneLine(rule.Validator)
		rule.Action = oneLine(rule.Action)
		rule.When = strings.ReplaceAll(oneLine(rule.When), "`", "'")
		rule.Why = oneLine(rule.Why)
	}

	guards := data.Guards
	guards.ProtectedPaths = inCode(oneLines(guards.ProtectedPaths))
	guards.TrustedServers = oneLines(guards.TrustedServers)
	guards.TrustedSources = oneLines(guards.TrustedSources)
	guards.ToolPhaseChecks = oneLines(guards.ToolPhaseChecks)

	for i := range guards.Checks {
		guards.Checks[i].Name = oneLine(guards.Checks[i].Name)
		guards.Checks[i].Commands = inCode(oneLines(guards.Checks[i].Commands))
	}
}
