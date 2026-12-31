// Package suggest generates a KLAUDIUSH.md file documenting active validation rules
// for Claude Code. This gives Claude upfront knowledge of conventions, avoiding
// trial-and-error validation failures.
package suggest

import (
	"github.com/smykla-skalski/klaudiush/pkg/config"
)

const (
	prTitleStyleConventional = "conventional"
	prTitleStyleNone         = "none"
)

// SuggestData is the top-level data struct consumed by the template.
type SuggestData struct {
	Version  string
	Hash     string
	Commit   *CommitRulesData
	Push     *PushRulesData
	Branch   *BranchRulesData
	PR       *PRRulesData
	Linters  []FileLinterData
	Secrets  *SecretsRulesData
	Shell    *ShellRulesData
	Rules    []CustomRuleData
	Guards   *GuardRulesData
	Cascades []CascadeData
}

// CommitRulesData holds git commit validation rules.
type CommitRulesData struct {
	RequiredFlags      []string
	CheckStagingArea   bool
	TitleMaxLength     int
	BodyMaxLineLength  int
	BodyLineTolerance  int
	ConventionalCommit bool
	CommitStyle        string
	RequireScope       bool
	ValidTypes         []string
	ForbiddenPatterns  []string
	BlockInfraScope    bool
	BlockPRReferences  bool
	BlockAIAttribution bool
}

// PushRulesData holds git push validation rules.
type PushRulesData struct {
	BlockedRemotes        []string
	AllowedRemotePriority []string
	RequireTracking       bool
}

// BranchRulesData holds branch naming rules.
type BranchRulesData struct {
	RequireType       bool
	ValidTypes        []string
	ProtectedBranches []string
	AllowUppercase    bool
}

// PRRulesData holds PR validation rules.
type PRRulesData struct {
	TitleMaxLength     int
	RequireBody        bool
	TitleStyle         string
	ValidTypes         []string
	ForbiddenPatterns  []string
	BlockAIAttribution bool
}

// FileLinterData describes a single file linter.
type FileLinterData struct {
	Name     string
	FileType string
	Tool     string
}

// SecretsRulesData holds secrets detection configuration.
type SecretsRulesData struct {
	UseGitleaks      bool
	BlockOnDetection bool
	AllowListCount   int
}

// ShellRulesData holds shell validation configuration.
type ShellRulesData struct {
	CheckAllCommands bool
}

// CustomRuleData describes a user-defined rule.
type CustomRuleData struct {
	Name      string
	Validator string
	Action    string
	Priority  int
	When      string
	Why       string
}

// CascadeData describes a known failure cascade.
type CascadeData struct {
	SourceCode string
	TargetCode string
}

// Collect extracts all relevant info from config into a SuggestData struct.
func Collect(cfg *config.Config, ver string) *SuggestData {
	if cfg == nil {
		cfg = &config.Config{}
	}

	data := &SuggestData{
		Version: ver,
	}

	validators := cfg.GetValidators()

	data.Commit = collectCommitRules(validators.GetGit())
	data.Push = collectPushRules(validators.GetGit())
	data.Branch = collectBranchRules(validators.GetGit())
	data.PR = collectPRRules(validators.GetGit())
	data.Linters = collectLinters(validators.GetFile())
	data.Secrets = collectSecrets(validators.GetSecrets())
	data.Shell = collectShell(validators)
	data.Rules = collectCustomRules(cfg.GetRules())
	data.Guards = collectGuards(cfg)
	data.Cascades = collectCascades()
	sanitize(data)

	return data
}

func collectCommitRules(git *config.GitConfig) *CommitRulesData {
	commit := git.Commit
	if commit != nil && !commit.IsEnabled() {
		return nil
	}

	data := &CommitRulesData{
		RequiredFlags:      []string{"-s", "-S"},
		CheckStagingArea:   true,
		TitleMaxLength:     config.DefaultTitleMaxLength,
		BodyMaxLineLength:  config.DefaultBodyMaxLineLength,
		BodyLineTolerance:  config.DefaultBodyLineTolerance,
		ConventionalCommit: true,
		CommitStyle:        config.DefaultCommitStyle,
		RequireScope:       true,
		ValidTypes:         config.DefaultValidTypes,
		ForbiddenPatterns:  config.DefaultForbiddenPatterns,
		BlockInfraScope:    true,
		BlockPRReferences:  true,
		BlockAIAttribution: true,
	}

	if commit == nil {
		return data
	}

	if len(commit.RequiredFlags) > 0 {
		data.RequiredFlags = commit.RequiredFlags
	}

	if commit.CheckStagingArea != nil {
		data.CheckStagingArea = *commit.CheckStagingArea
	}

	msg := commit.Message
	if msg == nil {
		return data
	}

	if msg.TitleMaxLength != nil {
		data.TitleMaxLength = *msg.TitleMaxLength
	}

	if msg.BodyMaxLineLength != nil {
		data.BodyMaxLineLength = *msg.BodyMaxLineLength
	}

	if msg.BodyLineTolerance != nil {
		data.BodyLineTolerance = *msg.BodyLineTolerance
	}

	if msg.ConventionalCommits != nil {
		data.ConventionalCommit = *msg.ConventionalCommits
	}

	if msg.CommitStyle != "" {
		data.CommitStyle = msg.CommitStyle
	}

	if msg.RequireScope != nil {
		data.RequireScope = *msg.RequireScope
	}

	if len(msg.ValidTypes) > 0 {
		data.ValidTypes = msg.ValidTypes
	}

	if len(msg.ForbiddenPatterns) > 0 {
		data.ForbiddenPatterns = msg.ForbiddenPatterns
	}

	if msg.BlockInfraScopeMisuse != nil {
		data.BlockInfraScope = *msg.BlockInfraScopeMisuse
	}

	if msg.BlockPRReferences != nil {
		data.BlockPRReferences = *msg.BlockPRReferences
	}

	if msg.BlockAIAttribution != nil {
		data.BlockAIAttribution = *msg.BlockAIAttribution
	}

	return data
}

func collectPushRules(git *config.GitConfig) *PushRulesData {
	if git.Push != nil && !git.Push.IsEnabled() {
		return nil
	}

	data := &PushRulesData{
		AllowedRemotePriority: []string{"origin", "upstream"},
		RequireTracking:       true,
	}

	push := git.Push
	if push == nil {
		return data
	}

	if len(push.BlockedRemotes) > 0 {
		data.BlockedRemotes = push.BlockedRemotes
	}

	if len(push.AllowedRemotePriority) > 0 {
		data.AllowedRemotePriority = push.AllowedRemotePriority
	}

	if push.RequireTracking != nil {
		data.RequireTracking = *push.RequireTracking
	}

	return data
}

func collectBranchRules(git *config.GitConfig) *BranchRulesData {
	if git.Branch != nil && !git.Branch.IsEnabled() {
		return nil
	}

	data := &BranchRulesData{
		RequireType:       true,
		ValidTypes:        config.DefaultValidBranchTypes,
		ProtectedBranches: config.DefaultProtectedBranches,
	}

	branch := git.Branch
	if branch == nil {
		return data
	}

	if branch.RequireType != nil {
		data.RequireType = *branch.RequireType
	}

	if len(branch.ValidTypes) > 0 {
		data.ValidTypes = branch.ValidTypes
	}

	if len(branch.ProtectedBranches) > 0 {
		data.ProtectedBranches = branch.ProtectedBranches
	}

	if branch.AllowUppercase != nil {
		data.AllowUppercase = *branch.AllowUppercase
	}

	return data
}

func collectPRRules(git *config.GitConfig) *PRRulesData {
	if git.PR != nil && !git.PR.IsEnabled() {
		return nil
	}

	data := &PRRulesData{
		TitleMaxLength:     config.DefaultTitleMaxLength,
		RequireBody:        true,
		TitleStyle:         prTitleStyleConventional,
		ValidTypes:         config.DefaultValidTypes,
		ForbiddenPatterns:  config.DefaultForbiddenPatterns,
		BlockAIAttribution: true,
	}

	pr := git.PR
	if pr == nil {
		return data
	}

	if pr.TitleMaxLength != nil {
		data.TitleMaxLength = *pr.TitleMaxLength
	}

	if pr.RequireBody != nil {
		data.RequireBody = *pr.RequireBody
	}

	if pr.TitleStyle != "" {
		data.TitleStyle = pr.TitleStyle
	} else if pr.TitleConventionalCommits != nil && !*pr.TitleConventionalCommits {
		data.TitleStyle = prTitleStyleNone
	}

	if len(pr.ValidTypes) > 0 {
		data.ValidTypes = pr.ValidTypes
	}

	if len(pr.ForbiddenPatterns) > 0 {
		data.ForbiddenPatterns = pr.ForbiddenPatterns
	}

	if pr.BlockAIAttribution != nil {
		data.BlockAIAttribution = *pr.BlockAIAttribution
	}

	return data
}

func collectLinters(file *config.FileConfig) []FileLinterData {
	type linterEntry struct {
		data    FileLinterData
		enabled bool
	}

	entries := []linterEntry{
		{
			data: FileLinterData{
				Name:     "Markdown",
				FileType: "*.md",
				Tool:     "markdownlint + custom rules",
			},
			enabled: isLinterEnabled(file, "markdown"),
		},
		{
			data: FileLinterData{
				Name:     "ShellScript",
				FileType: "*.sh, *.bash",
				Tool:     "shellcheck",
			},
			enabled: isLinterEnabled(file, "shellscript"),
		},
		{
			data: FileLinterData{
				Name:     "Terraform",
				FileType: "*.tf",
				Tool:     "tofu/terraform fmt + tflint",
			},
			enabled: isLinterEnabled(file, "terraform"),
		},
		{
			data: FileLinterData{
				Name:     "Workflow",
				FileType: ".github/workflows/*.yml",
				Tool:     "actionlint",
			},
			enabled: isLinterEnabled(file, "workflow"),
		},
		{
			data: FileLinterData{
				Name:     "Go",
				FileType: "*.go",
				Tool:     "gofumpt",
			},
			enabled: isLinterEnabled(file, "gofumpt"),
		},
		{
			data: FileLinterData{
				Name:     "Python",
				FileType: "*.py",
				Tool:     "ruff",
			},
			enabled: isLinterEnabled(file, "python"),
		},
		{
			data: FileLinterData{
				Name:     "JavaScript",
				FileType: "*.js, *.ts, *.jsx, *.tsx",
				Tool:     "oxlint",
			},
			enabled: isLinterEnabled(file, "javascript"),
		},
		{
			data: FileLinterData{
				Name:     "Rust",
				FileType: "*.rs",
				Tool:     "rustfmt",
			},
			enabled: isLinterEnabled(file, "rust"),
		},
	}

	var result []FileLinterData

	for _, e := range entries {
		if e.enabled {
			result = append(result, e.data)
		}
	}

	return result
}

// isLinterEnabled checks if a specific file linter is enabled.
// Returns true if config is nil (default: enabled).
func isLinterEnabled(file *config.FileConfig, name string) bool {
	if file == nil {
		return true
	}

	switch name {
	case "markdown":
		return file.Markdown == nil || file.Markdown.IsEnabled()
	case "shellscript":
		return file.ShellScript == nil || file.ShellScript.IsEnabled()
	case "terraform":
		return file.Terraform == nil || file.Terraform.IsEnabled()
	case "workflow":
		return file.Workflow == nil || file.Workflow.IsEnabled()
	case "gofumpt":
		return file.Gofumpt == nil || file.Gofumpt.IsEnabled()
	case "python":
		return file.Python == nil || file.Python.IsEnabled()
	case "javascript":
		return file.JavaScript == nil || file.JavaScript.IsEnabled()
	case "rust":
		return file.Rust == nil || file.Rust.IsEnabled()
	default:
		return true
	}
}

func collectSecrets(secrets *config.SecretsConfig) *SecretsRulesData {
	data := &SecretsRulesData{
		BlockOnDetection: true,
	}

	if secrets == nil || secrets.Secrets == nil {
		return data
	}

	s := secrets.Secrets
	if !s.IsEnabled() {
		return nil
	}

	data.UseGitleaks = s.IsUseGitleaksEnabled()
	data.BlockOnDetection = s.IsBlockOnDetectionEnabled()
	data.AllowListCount = len(s.AllowList)

	return data
}

func collectShell(validators *config.ValidatorsConfig) *ShellRulesData {
	data := &ShellRulesData{}

	if validators.Shell == nil || validators.Shell.Backtick == nil ||
		!validators.Shell.Backtick.IsEnabled() {
		return data
	}

	data.CheckAllCommands = validators.Shell.Backtick.CheckAllCommands

	return data
}

func collectCustomRules(rules *config.RulesConfig) []CustomRuleData {
	if rules == nil || !rules.IsEnabled() || len(rules.Rules) == 0 {
		return nil
	}

	var result []CustomRuleData

	for _, rule := range rules.Rules {
		if !rule.IsRuleEnabled() {
			continue
		}

		validatorType := ""
		if rule.Match != nil {
			validatorType = rule.Match.ValidatorType
		}

		action := "block"
		if rule.Action != nil {
			action = rule.Action.GetActionType()
		}

		result = append(result, CustomRuleData{
			Name:      rule.Name,
			Validator: validatorType,
			Action:    action,
			Priority:  rule.Priority,
			When:      describeMatch(rule.Match),
			Why:       describeWhy(rule),
		})
	}

	return result
}

func collectCascades() []CascadeData {
	seedPairs := collectSeedPairs()
	cascades := make([]CascadeData, 0, len(seedPairs))

	for _, p := range seedPairs {
		cascades = append(cascades, CascadeData{
			SourceCode: p.Source,
			TargetCode: p.Target,
		})
	}

	return cascades
}
