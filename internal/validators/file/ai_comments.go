package file

import (
	"cmp"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/smykla-skalski/klaudiush/internal/validator"
	"github.com/smykla-skalski/klaudiush/pkg/config"
	"github.com/smykla-skalski/klaudiush/pkg/hook"
	"github.com/smykla-skalski/klaudiush/pkg/logger"
)

// defaultAICommentPatterns flag a comment that opens with an action verb that
// merely restates the adjacent code — the dominant tell of LLM-generated
// filler. Idiomatic doc comments open with the identifier name and useful
// comments open with a reason ("why"), so neither trips these patterns; only
// the "verb-first narration of what the next line does" style does.
var defaultAICommentPatterns = aiCommentPatterns(`(^\s*|\s)(//|#)`)

var luaAICommentPatterns = aiCommentPatterns(`--(?:\[=*\[)?`)

var sandboxAICommentPatterns = aiCommentPatterns(`^;+`)

func aiCommentPatterns(marker string) []string {
	return []string{
		// A comment opening (optionally after "the"/"a") with a verb whose only
		// job is to describe the mechanics of the following statement.
		`(?i)` + marker + `\s*(the\s+|a\s+|an\s+)?` +
			`(initiali[sz]|set|reset|get|loop|iterate|check|return|` +
			`creat|mak|build|construct|instantiat|` +
			`call|invok|execut|run|increment|decrement|` +
			`add|append|prepend|insert|push|` +
			`remov|delet|clear|pop|drop|updat|modif|chang|` +
			`handl|process|pars|format|convert|encod|decod|` +
			`serializ|deserializ|marshal|unmarshal|comput|calculat|` +
			`assign|declar|defin|configur|register|setup|` +
			`open|clos|read|writ|load|sav|stor|fetch|send|receiv|` +
			`wait|start|stop|begin|print|log|output|emit|dispatch|` +
			`render|draw|filter|sort|find|search|count|` +
			`validat|verif|ensur|sanitiz|normaliz|` +
			`copy|mov|renam|split|join|trim|replac|compar|` +
			`toggl|enabl|disabl|mark|lock|bind|connect)` +
			`(e|es|ed|d|s|ing|ping|ting|ning|ling|ging|ies|ied|y)?\b`,
		// "This function/method/... does/is/handles/..." restatements.
		`(?i)` + marker + `\s*this\s+(function|method|class|struct|interface|type|` +
			`variable|field|constant|value|helper|wrapper|package)\s+` +
			`(does|is|are|will|handles?|returns?|sets?|gets?|` +
			`represents?|holds?|stores?|contains?|provides?)\b`,
	}
}

// aiGenericDocComment matches doc comments that avoid the declaration name and
// instead narrate the declaration kind. These are still filler comments.
var aiGenericDocComment = regexp.MustCompile(
	`(?i)^\s*this\s+(function|method|class|struct|interface|type|` +
		`variable|field|constant|value|helper|wrapper|package)\b`,
)

// aiTodoMarker matches a comment that opens with a task or annotation marker.
// These carry intent ("what still needs doing") rather than restating code and
// are always allowed.
var aiTodoMarker = regexp.MustCompile(
	`(?i)^\s*(TODO|FIXME|HACK|XXX|BUG|WARNING|NOTE|` +
		`OPTIMI[SZ]E|REVIEW|DEPRECATED)\b|^\s*@\w+`,
)

// aiTestPhaseMarker matches BDD-style phase markers commonly used in tests.
// They structure test intent rather than narrating implementation details.
var aiTestPhaseMarker = regexp.MustCompile(
	`(?i)^\s*(given|when|then|arrange|act|assert)\b`,
)

// aiDirectiveMarker matches machine-readable directives and interpreter hints
// that must never be treated as prose: shebangs, build constraints, codegen and
// linter pragmas, and character-encoding cookies. These are load-bearing
// (flagging them would break compilation or tooling), so they are always
// allowed regardless of policy. Matched against the comment body with leading
// whitespace trimmed.
var aiDirectiveMarker = regexp.MustCompile(
	`(?i)^(` +
		`go:` + // Go compiler directives
		`|line\b|export\b` + // cgo //line, //export
		`|\+build\b` + // legacy build tags
		`|nolint\b` + // linter pragma
		`|-\*-|coding[:=]` + // character-encoding cookie
		`|type:|noqa\b|pragma\b` + // Python type/coverage pragmas
		`|(py(lint|right)|mypy|flake8|ruff|isort|fmt):` +
		`|shellcheck\b|swiftlint:` +
		`|eslint-|@ts-|prettier-ignore|biome-ignore|oxlint-|istanbul\b|c8\b|@flow\b` +
		`)`,
)

// aiExceptionToken matches an inline EXC:<CODE>:<reason> escape token, letting a
// genuinely load-bearing comment opt out of the block. Mirrors the exception
// token format used elsewhere (see internal/exceptions).
var aiExceptionToken = regexp.MustCompile(`(?:^|\s)EXC:[A-Z]{2,10}[0-9]{1,5}:\S`)

// nonStrictExtensions are file types whose comments are ordinarily
// human-authored documentation (config, markup, data, shell) rather than inline
// code narration. For these the validator keeps pattern-based behaviour instead
// of the strict block-all policy.
var nonStrictExtensions = map[string]bool{
	".toml": true, ".yaml": true, ".yml": true, ".json": true, ".jsonc": true,
	".json5": true, ".md": true, ".markdown": true, ".mdx": true, ".txt": true,
	".rst": true, ".ini": true, ".cfg": true, ".conf": true, ".config": true,
	".env": true, ".properties": true, ".lock": true, ".csv": true, ".tsv": true,
	".xml": true, ".html": true, ".htm": true, ".svg": true, ".sql": true,
	".mk": true, ".sh": true, ".bash": true, ".zsh": true, ".fish": true,
	".ksh": true, ".ps1": true,
}

// nonStrictBasenames are extension-less files whose comments are documentation.
var nonStrictBasenames = map[string]bool{
	"makefile": true, "gnumakefile": true, "dockerfile": true,
	".gitignore": true, ".dockerignore": true, ".gitattributes": true,
}

// aiDocDecl matches a source line that declares a symbol or package.
// A leading comment block directly above such a line is its documentation and
// is allowed even when it opens with a verb. A tagged struct field counts: code
// generators publish those comments as API documentation, so removing them
// removes the description from the generated schema.
var aiDocDecl = regexp.MustCompile(
	`^\s*(` +
		`package\s+[A-Za-z_]` + // Go package doc
		`|func\s+(\([^)]*\)\s*)?[A-Za-z_]` + // Go func or method
		`|type\s+(\(|[A-Za-z_])` + // Go type or block
		`|(const|var)\s+(\(|[A-Za-z_])` + // Go const/var or block
		`|export\b` + // JS/TS export
		`|(async\s+)?(def|class)\s+[A-Za-z_]` + // Python def/class
		`|[A-Za-z_][\w.]*(\s+[\w*\[\]./]+)?\s+\x60` + // Go struct field with a tag
		`)`,
)

// aiGoStatement matches an indented Go line opening with a keyword. Go
// writes those indented only inside a function body, where a comment above
// them is an inline one, not documentation; a raw string after one such as
// "return" would otherwise read as a tagged struct field.
var aiGoStatement = regexp.MustCompile(
	`^\s+(type|const|var|return|case|default|go|defer|goto|break|continue|` +
		`fallthrough|select|switch|if|for|else)\b`,
)

// isShebangOrDocMarker reports whether the comment body (marker stripped, not
// trimmed) is a shebang (#!), a Rust doc comment (///) or a Rust inner doc
// comment (//!). These sit flush against the marker, so a leading space (an
// ordinary comment like "// /tmp/foo") is intentionally not matched.
func isShebangOrDocMarker(body string) bool {
	return len(body) > 0 && (body[0] == '/' || body[0] == '!')
}

// commentBody strips the marker at idx, including Lua long-bracket openers.
func commentBody(line string, idx int) string {
	if line[idx] == ';' {
		return strings.TrimLeft(line[idx:], ";")
	}

	if line[idx] == '#' {
		return line[idx+1:]
	}

	if strings.HasPrefix(line[idx:], "--") {
		_, size := luaLongBracket(line[idx+2:])

		return line[idx+2+size:]
	}

	return line[idx+2:]
}

// AICommentValidator flags in-body comments. In strict mode it blocks every
// comment in a source file except task markers, machine directives, doc
// comments, Go test phase markers, and comments carrying an EXC: token. In filler
// mode it blocks only comments matching the configured patterns.
type AICommentValidator struct {
	validator.BaseValidator
	config          *config.AICommentValidatorConfig
	patterns        []*regexp.Regexp
	luaPatterns     []*regexp.Regexp
	sandboxPatterns []*regexp.Regexp
}

// NewAICommentValidator creates a new AICommentValidator.
func NewAICommentValidator(
	log logger.Logger,
	cfg *config.AICommentValidatorConfig,
	ruleAdapter validator.RuleChecker,
) *AICommentValidator {
	v := &AICommentValidator{
		BaseValidator: *validator.NewBaseValidatorWithRules("validate-ai-comments", log, ruleAdapter),
		config:        cfg,
	}

	v.patterns = compilePatterns(log, "AI comment", v.getPatterns())

	v.luaPatterns = v.patterns

	if cfg == nil || len(cfg.Patterns) == 0 {
		v.luaPatterns = compilePatterns(log, "Lua AI comment", luaAICommentPatterns)
		v.sandboxPatterns = compilePatterns(log, "Sandbox AI comment", sandboxAICommentPatterns)
	}

	return v
}

// aiCommentHeader is the message header shown when a filler comment is blocked.
const aiCommentHeader = "Filler comments that only restate the code are not allowed"

// aiCommentStrictHeader is shown when strict mode blocks an in-body comment.
const aiCommentStrictHeader = "Inline comments are not allowed — write self-explanatory code instead.\n" +
	"Allowed: task/annotation markers, non-generic declaration doc comments,\n" +
	"standalone Go *_test.go phase markers, and machine directives. To keep a\n" +
	"comment, append an exception token, e.g.\n" +
	"// EXC:FILE011:documents-a-non-obvious-invariant."

// Validate blocks in-body comments per the configured mode, exempting task
// markers, machine directives, doc comments, Go test phase markers, and comments
// carrying an EXC: token.
func (v *AICommentValidator) Validate(
	ctx context.Context,
	hookCtx *hook.Context,
) *validator.Result {
	if result := v.CheckRules(ctx, hookCtx); result != nil {
		return result
	}

	content := getWriteOrEditContent(hookCtx)
	if content == "" {
		return validator.Pass()
	}

	path := hookCtx.GetFilePath()
	if hookCtx.Derived && path == os.DevNull {
		return validator.Pass()
	}

	strict := v.strictForPath(path)
	allowTestPhaseMarkers := allowsTestPhaseMarkers(path)

	cov := fileCoverage(hookCtx, false)

	scan := newCommentScan(hookCtx)

	patterns := v.patterns
	if scan.syntax.lua {
		patterns = v.luaPatterns
	} else if scan.syntax.comment == commentSemicolon && v.sandboxPatterns != nil {
		patterns = v.sandboxPatterns
		scan.matchFromMarker = true
	}

	violations := findAICommentViolations(
		content,
		patterns,
		strict,
		allowTestPhaseMarkers,
		scan,
	)
	if len(violations) == 0 {
		return cov.mark(validator.Pass())
	}

	header := aiCommentHeader
	if strict {
		header = aiCommentStrictHeader
	}

	return cov.mark(validator.FailWithRef(
		validator.RefAIComments,
		formatPatternViolations(header, violations),
	))
}

// strictForPath reports whether the strict block-all policy applies to the given
// file. Filler mode disables it, and config/markup/data/shell files always use
// pattern-based behaviour so their ordinary documentation comments are allowed.
func (v *AICommentValidator) strictForPath(path string) bool {
	if v.config == nil || v.config.Mode != config.AICommentModeStrict {
		return false
	}

	base := strings.ToLower(filepath.Base(path))
	if nonStrictBasenames[base] {
		return false
	}

	// filepath.Ext(".env") is "" — treat a leading-dot name with no other dot
	// as its own extension so dotfiles like .env classify correctly.
	ext := strings.ToLower(filepath.Ext(base))
	if ext == "" && strings.HasPrefix(base, ".") {
		ext = base
	}

	return !nonStrictExtensions[ext]
}

// allowsTestPhaseMarkers reports whether BDD-style test phase comments should
// be exempted for the given file.
func allowsTestPhaseMarkers(path string) bool {
	base := strings.ToLower(filepath.Base(path))

	return strings.HasSuffix(base, "_test.go")
}

// findAICommentViolations reports blocked comments. Task markers, machine
// directives, exception tokens, doc comments, and Go test phase markers
// are always exempt. In strict mode every other comment is a violation; in
// filler mode only comments matching a pattern are. An Edit is checked from
// each of its leads, and a line blocked from any lead is reported once.
func findAICommentViolations(
	content string,
	patterns []*regexp.Regexp,
	strict bool,
	allowTestPhaseMarkers bool,
	scan commentScan,
) []violation {
	leads := scan.leads
	if len(leads) == 0 {
		leads = []editLead{{}}
	}

	var violations []violation

	seen := make(map[int]bool)

	for _, lead := range leads {
		for _, v := range findLeadViolations(
			content, patterns, strict, allowTestPhaseMarkers, scan, lead,
		) {
			if !seen[v.line] {
				seen[v.line] = true
				violations = append(violations, v)
			}
		}
	}

	slices.SortStableFunc(violations, func(a, b violation) int {
		return cmp.Compare(a.line, b.line)
	})

	return violations
}

// findLeadViolations is findAICommentViolations for one lead: content is
// scanned from the lead's state, with its prefix on the first line and its
// suffix as context for doc comments.
func findLeadViolations(
	content string,
	patterns []*regexp.Regexp,
	strict bool,
	allowTestPhaseMarkers bool,
	scan commentScan,
	lead editLead,
) []violation {
	var violations []violation

	lines := strings.Split(content, "\n")
	lines[0] = lead.prefix + lines[0]
	docLines := withFollowingSource(lines, lead.suffix)
	metadata := pep723Metadata(lines, docLines, scan, lead)

	state := lead.state

	for i, line := range lines {
		var spans []commentSpan

		spans, state = scanLineComments(line, state, scan.syntax)
		state = scan.lineStart(state)

		for _, span := range spans {
			fragment := line[:span.end]
			doc := isFullLineComment(fragment, span.start) &&
				precedesDocDecl(docLines, i, scan.goSource)

			start := span.start
			if scan.matchFromMarker {
				fragment, start = fragment[start:], 0
			}

			directive := lineCommentViolation(fragment, start, patterns,
				strict, allowTestPhaseMarkers, doc, metadata[i])
			if directive != "" {
				violations = append(violations, violation{line: i + 1, directive: directive})
				break
			}
		}
	}

	return violations
}

func scanLineComments(
	line string,
	state stringState,
	syntax langSyntax,
) ([]commentSpan, stringState) {
	if syntax.lua {
		return scanLuaComments(line, state)
	}

	idx, end := findCommentStart(line, state, syntax)
	if idx < 0 {
		return nil, end
	}

	return []commentSpan{{start: idx, end: len(line)}}, end
}

func lineCommentViolation(
	line string,
	idx int,
	patterns []*regexp.Regexp,
	strict, allowTestPhaseMarkers, doc, metadata bool,
) string {
	body := commentBody(line, idx)
	if aiTodoMarker.MatchString(body) || (line[idx] != ';' && isShebangOrDocMarker(body)) ||
		aiDirectiveMarker.MatchString(strings.TrimLeft(body, " \t")) ||
		aiExceptionToken.MatchString(body) || metadata {
		return ""
	}

	if allowTestPhaseMarkers && isFullLineComment(line, idx) &&
		aiTestPhaseMarker.MatchString(body) {
		return ""
	}

	if doc && !aiGenericDocComment.MatchString(body) {
		return ""
	}

	if strict {
		return strings.TrimSpace(line[idx:])
	}

	for _, pattern := range patterns {
		if match := commentMatch(pattern, line, idx); match != "" {
			return strings.TrimSpace(match)
		}
	}

	return ""
}

// pep723Metadata reports which payload lines belong to a PEP 723 metadata
// block in a Python file. An Edit's block is matched against the file text
// around it, so a line edited inside an existing block is still recognised.
// An Edit with no old_string joins lines from several hunks whose positions
// are unknown, so none of its lines are exempt.
func pep723Metadata(lines, docLines []string, scan commentScan, lead editLead) []bool {
	inBlock := make([]bool, len(lines))
	if !scan.syntax.python || scan.lineLocalTriple || lead.noMetadata {
		return inBlock
	}

	around := make([]string, 0, len(lead.before)+len(docLines))
	around = append(append(around, lead.before...), docLines...)

	copy(inBlock, pep723Lines(around, lead.beforeState, scan)[len(lead.before):])

	return inBlock
}

// maxDocContextLines bounds the source lines after an Edit that are read to
// find the declaration a comment documents.
const maxDocContextLines = 256

// withFollowingSource returns lines with the file text after an Edit's
// old_string appended, so a comment the Edit touches still sees the
// declaration it documents. Only the returned copy holds that text.
func withFollowingSource(lines []string, suffix string) []string {
	if suffix == "" {
		return lines
	}

	rest := strings.Split(suffix, "\n")
	out := make([]string, 0, len(lines)+len(rest)-1)
	out = append(out, lines...)
	out[len(out)-1] += rest[0]

	return append(out, rest[1:]...)
}

// commentMatch returns the first match of pattern on line that reaches the
// comment starting at idx. A match that ends before the comment lies in code,
// such as a C "#define" or a JavaScript "#count", and is skipped.
func commentMatch(pattern *regexp.Regexp, line string, idx int) string {
	for _, loc := range pattern.FindAllStringIndex(line, -1) {
		if loc[1] > idx {
			return line[loc[0]:loc[1]]
		}
	}

	return ""
}

// isFullLineComment reports whether the comment starting at line[idx] is a
// standalone comment rather than a trailing (inline) one, such as a comment
// after a Rust attribute; only standalone comments can document a declaration.
func isFullLineComment(line string, idx int) bool {
	return strings.TrimSpace(line[:idx]) == ""
}

// precedesDocDecl reports whether the comment at index i is part of a leading
// comment block whose first non-comment line declares a symbol or package.
// Lines starting with "#" do not end the block, so a Rust attribute or a
// preprocessor directive may sit between a comment and its declaration. A
// blank line breaks the association (it is no longer a doc comment). In Go
// a local declaration inside a function body does not count.
func precedesDocDecl(lines []string, i int, goSource bool) bool {
	for j := i + 1; j < len(lines); j++ {
		trimmed := strings.TrimSpace(lines[j])
		if trimmed == "" {
			return false
		}

		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "#") {
			continue
		}

		if goSource && aiGoStatement.MatchString(lines[j]) {
			return false
		}

		return aiDocDecl.MatchString(lines[j])
	}

	return false
}

// getPatterns returns the configured patterns or defaults.
func (v *AICommentValidator) getPatterns() []string {
	if v.config != nil && len(v.config.Patterns) > 0 {
		return v.config.Patterns
	}

	return defaultAICommentPatterns
}

// Category returns the validator category for parallel execution.
// AICommentValidator uses CategoryCPU because it only does pattern matching.
func (*AICommentValidator) Category() validator.ValidatorCategory {
	return validator.CategoryCPU
}
