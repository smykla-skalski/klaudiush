package parser

import (
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/smykla-skalski/klaudiush/internal/xdg"
)

// astWalker walks the AST and extracts commands and file operations. via
// lists the programs that launched what it walks, outermost first.
type astWalker struct {
	via        []string
	commands   []Command
	fileWrites []FileWrite
	// dynamicWrites counts output redirects whose target name comes from
	// command output, so it is unknown until the command runs.
	dynamicWrites    int
	dynamicWriteLocs []Location
	// unit is the shell text this walker walks, and launchedAt the place in
	// its parent's unit of the command that ran it.
	unit       string
	launchedAt Location
	// parent is the walker of the script that runs this one. What it recorded
	// earlier on the line (writes, git config) is in place when this runs.
	parent     *astWalker
	currentDir string // Tracks the effective working directory from cd commands
	// stdinByCall maps a CallExpr to the content fed to its stdin (heredoc or
	// piped echo/printf). Populated when a Stmt or pipeline is visited, then
	// consumed when the corresponding CallExpr is extracted into a Command.
	stdinByCall map[*syntax.CallExpr]callInput
	// stdinFileByCall maps a CallExpr to the file redirected to its stdin (<).
	stdinFileByCall map[*syntax.CallExpr]string
	// assignments records literal NAME=value assignments, both standalone and
	// as a prefix on a command, so consumers can resolve a variable used later
	// in the same command line.
	assignments  map[string]string
	unknownVars  map[string]bool
	safeAssigns  map[*syntax.Assign]bool
	safeNamerefs map[*syntax.Assign]bool
	chainAssigns map[*syntax.Assign]bool
	namerefs     map[string]string
	exported     map[string]bool
	allExport    bool
	chained      []string
	certain      map[*syntax.Stmt]certainty
	loopCalls    map[*syntax.CallExpr]bool
	// loopScopes holds, per call in a loop, the variables no pass of the
	// loop changes; loopStable is the set of the call being walked.
	loopScopes map[*syntax.CallExpr]map[string]string
	loopStable map[string]string
	// shellAssigned names the variables assigned in the shell this walker
	// runs in, past the last new shell, whose values that shell has.
	shellAssigned map[string]bool
	inLoop        bool
	outerLoop     bool
	distrust      bool
	lenient       bool
	scriptRun     scriptRun
	launchSeq     int
	// depth counts the launchers, scripts and aliases that led here.
	depth int
	// resolver answers what the command text cannot: environment, script
	// files, program identity and git aliases.
	resolver Resolver
	// aliases and funcs hold the aliases and functions defined earlier on the
	// line, so a later call is followed into what it runs.
	aliases map[string]string
	funcs   map[string]string
	// sureFuncs names the functions of funcs the top-level shell is sure to
	// have defined: a call to one runs the function, never a program.
	sureFuncs map[string]bool
	// scriptFiles holds the content of process substitutions by stand-in path.
	scriptFiles     map[string]string
	pipedByCall     map[*syntax.CallExpr]string
	untrustedByCall map[*syntax.CallExpr]string
	// overriddenByCall marks the calls whose literal stdin a later redirect
	// may replace, as in <<'EOF' <&3.
	overriddenByCall map[*syntax.CallExpr]bool
	stdinFed         bool
	stdinReplaced    bool
	// state is shared by every walker of one parse.
	state *parseState
	// expanding holds the aliases, functions and git aliases being expanded
	// on the way here, so a definition is never expanded inside itself.
	expanding map[string]bool
	// following holds the states script files are followed in on the way
	// here.
	following []string
	// literal marks a walker over a string found in interpreter code: its
	// top-level commands count only when they name something tracked.
	literal bool
	// prose marks a walker over a plain string literal in interpreter code,
	// where a git word no subcommand stands for is a message.
	prose bool
	// dirUnknown records that a cd went somewhere that cannot be resolved.
	dirUnknown bool
	// dirComputed records a cd to a directory computed by a command
	// substitution, whose output the walker does not see, so the directory
	// it tracks may be wrong.
	dirComputed bool
	// dirStack holds the directories pushd saved.
	dirStack        []string
	dirStackUnknown []bool
	// dirSynced records that a cd set PWD, which then no longer holds a
	// value assigned on the line.
	dirSynced bool
	// dirConditional records that the last directory mutation may not run.
	dirConditional bool
	// scope caches the variable snapshot until an assignment changes it;
	// scopeDynamic is the dynamicVersion it was taken at.
	scope        *VarScope
	scopeDynamic int

	startupUnset    map[string]bool
	loopStartup     map[string]bool
	stmtFuncs       map[string][]string
	startupPending  map[string]syntax.Pos
	startupDeferred map[string]bool
	caseChanged     bool
	forwarded       map[string]writtenArg
}

// parseState is shared by a walker and all the child walkers of one parse.
// opacities explains why the parse is truncated, moreOpacities records that
// some explanations were dropped, budgetReported keeps the exhausted work
// budget from being explained more than once, and setupOpacities counts the
// kept opacities that name a setup tool.
type parseState struct {
	// dynamicVars names variables last assigned a value from command
	// output, arithmetic or an append, which assignments cannot hold.
	dynamicVars map[string]bool
	// dynamicVersion counts changes to dynamicVars.
	dynamicVersion int
	opacities      []Opacity
	moreOpacities  bool
	budgetReported bool
	lenientWork    int
	setupOpacities int
	// work is how many more commands and scripts may be followed. Fan-out
	// through functions, aliases or scripts would otherwise grow without
	// bound and push the hook past its timeout, which lets the command run.
	work int
	// truncated records that something could not be inspected, so the parse
	// fails closed.
	truncated bool
	// seq orders commands and file writes across nested scripts.
	seq int
	// unglobbed holds heredoc bodies and here-strings, which zsh passes as
	// data without globbing, so glob qualifiers in them run nothing.
	unglobbed map[*syntax.Word]bool
	// pathChanged records that the line changes PATH or the shell's command
	// table, so a bare name may no longer run what it runs outside it.
	pathChanged   bool
	untrusted     bool
	outputRouted  bool
	arrays        map[string]bool
	expandedWords map[string]bool
	// evalSetups names the setup tool whose output an eval call runs, by
	// the call's seq.
	evalSetups     map[int]string
	unseenSubsts   map[string]string
	pipedStdin     map[int]string
	untrustedStdin map[int]string
	// overriddenStdin holds, by seq, the commands whose literal stdin a later
	// redirect may replace (see overriddenByCall).
	overriddenStdin map[int]bool
	// distinct holds every distinct command recorded so far, so a pass that
	// confirms a script's repeat can tell whether it found anything new.
	distinct map[string]bool
	// repeated holds the states of scripts whose repeating pass was not
	// followed and still has to be confirmed.
	repeated map[string]bool
	// uniqueKeys counts the script states given keys that match nothing.
	uniqueKeys int

	namesUnknown bool
	arithmetic   bool
	// unitCalls caches the commands of each shell text by othersRun.
	unitCalls map[string][]unitCall
}

// spend takes one unit of work, reporting false once the budget is gone.
func (s *parseState) spend() bool {
	s.work--

	return s.work >= 0
}

// nextSeq returns the next position in execution order.
func (s *parseState) nextSeq() int {
	s.seq++

	return s.seq
}

// markUnglobbed records the heredoc bodies and here-strings of stmt.
// Command substitutions in them are still walked, and a shell reading one
// as its script parses it again.
func (w *astWalker) markUnglobbed(stmt *syntax.Stmt) {
	for _, redir := range stmt.Redirs {
		word := redir.Hdoc
		if redir.Op == syntax.WordHdoc {
			word = redir.Word
		}

		if word == nil {
			continue
		}

		if w.state.unglobbed == nil {
			w.state.unglobbed = make(map[*syntax.Word]bool)
		}

		w.state.unglobbed[word] = true
	}
}

// visit is called for each node in the AST.
func (w *astWalker) visit(node syntax.Node) bool {
	switch n := node.(type) {
	case *syntax.BinaryCmd:
		w.extractPipedStdin(n)

		if (n.Op == syntax.Pipe || n.Op == syntax.PipeAll) && !w.pipeFilter(n.Y) {
			w.noteOutputRoute()
		}
	case *syntax.CmdSubst:
		w.noteOutputRoute()

		if n.TempFile || n.ReplyVar {
			return true
		}

		w.walkIsolated(n.Stmts)

		return false
	case *syntax.CallExpr:
		w.extractCommand(n)
	case *syntax.ProcSubst:
		w.noteOutputRoute()
		w.markOutputSubst(n)
		w.walkIsolated(n.Stmts)

		return false
	case *syntax.FuncDecl:
		// The body runs only when the function is called, and each call is
		// followed with its arguments, so it is not walked here.
		w.defineFunc(n)

		return false
	case *syntax.DeclClause:
		w.extractDecl(n)
	case *syntax.ParamExp:
		w.forgetAssigned(n)
	case *syntax.ForClause:
		if iter, ok := n.Loop.(*syntax.WordIter); ok {
			w.forgetName(iter.Name.Value)
		}
	case *syntax.Stmt:
		w.noteSureFunc(n)
		w.extractRedirect(n)
		w.noteRedirectedOutput(n)
		w.noteStdinRedirects(n)

		if form := numericGlobQualifier(n); form != "" {
			w.opaque(OpacityZshGlobQualifier, form, "")
		}

		w.markUnglobbed(n)
	case *syntax.Word:
		if form := codeQualifier(n); form != "" && !w.state.unglobbed[n] {
			w.opaque(OpacityZshGlobQualifier, form, "")
		}
	case *syntax.Subshell:
		w.walkIsolated(n.Stmts)

		return false
	}

	return true
}

func (w *astWalker) walkIsolated(stmts []*syntax.Stmt) {
	dir := w.directoryState()
	defer w.restoreDirectory(dir)

	funcs, sureFuncs := maps.Clone(w.funcs), maps.Clone(w.sureFuncs)
	defer func() { w.funcs, w.sureFuncs = funcs, sureFuncs }()

	namerefs := maps.Clone(w.namerefs)
	defer func() { w.namerefs = namerefs }()

	for _, stmt := range stmts {
		markSafeNamerefs(stmt, w.safeNamerefs)
		syntax.Walk(stmt, w.visit)
	}
}

type callInput struct {
	content string
	text    *ShellText
	heredoc *syntax.Word
}

func (w *astWalker) recordStdin(call *syntax.CallExpr, content string, text ShellText) {
	resolved := w.resolveText(text)
	w.stdinByCall[call] = callInput{content: content, text: &resolved}
}

// noteRedirectedOutput notes a statement that may send output to a program:
// a redirect to a process substitution (cmd > >(sh)), an exec that redirects
// the shell's descriptors, a coprocess, or a named pipe another command may
// read as it is written. Its redirects are walked after the command itself,
// so they are checked here first.
func (w *astWalker) noteRedirectedOutput(stmt *syntax.Stmt) {
	_, coproc := stmt.Cmd.(*syntax.CoprocClause)
	call := callExprOf(stmt)
	execRedirect := len(stmt.Redirs) > 0 && isCommand(call, "exec")
	namedPipe := isCommand(call, "mkfifo") || isCommand(call, "mknod")

	if coproc || stmt.Coprocess || execRedirect || namedPipe ||
		slices.ContainsFunc(stmt.Redirs, func(r *syntax.Redirect) bool {
			return r.Word != nil &&
				slices.ContainsFunc(r.Word.Parts, func(part syntax.WordPart) bool {
					_, ok := part.(*syntax.ProcSubst)

					return ok
				})
		}) {
		w.noteOutputRoute()
	}
}

// noteOutputRoute records that the line hands some command's output to
// another (a pipe, a substitution, a redirect into a program). Text an
// interpreter prints may then run, so none of it counts as prose for the
// rest of the parse. A prose string itself runs nothing, so it routes
// nothing; a command string an interpreter runs (os.system) does.
func (w *astWalker) noteOutputRoute() {
	if !w.prose {
		w.state.outputRouted = true
	}
}

// pipeFilters only read and print or save their input; none runs any of it.
// sort (--compress-program) and rg (--pre) are left out: they can.
var pipeFilters = nameSet("head tail jq grep egrep fgrep wc uniq cut tr column nl cat tee")

// pipeFilter reports whether a pipeline stage is one of pipeFilters, written
// literally and not redefined on the line, so what flows into it is displayed
// rather than run. A stage with a redirect or a substitution (tee >(sh)) may
// hand its input on, and is walked only after the stage before it, so it is
// not a filter.
func (w *astWalker) pipeFilter(stmt *syntax.Stmt) bool {
	call := callExprOf(stmt)
	if call == nil || len(stmt.Redirs) > 0 || len(call.Assigns) > 0 || len(call.Args) == 0 ||
		!isLiteralWord(call.Args[0]) || anyWordDynamic(call.Args) {
		return false
	}

	name := wordToString(call.Args[0])

	return pipeFilters[name] && !w.defined(name) && !w.state.pathChanged
}

// extractPipedStdin handles "producer | consumer" pipelines, capturing the
// producer's literal output (echo/printf) as the consumer's stdin. This lets
// validators inspect messages fed via "git commit -F -". A consumer whose
// stdin is not captured is marked as reading a pipe.
func (w *astWalker) extractPipedStdin(bin *syntax.BinaryCmd) {
	if bin.Op != syntax.Pipe && bin.Op != syntax.PipeAll {
		return
	}

	producer := callExprOf(bin.X)
	consumer := callExprOf(bin.Y)

	if consumer != nil && producer != nil && w.capturePipedStdin(bin.X, producer, consumer) {
		return
	}

	w.markPiped(bin.Y, w.knownSetupTool([]*syntax.Stmt{bin.X}))
}

// capturePipedStdin records what a simple producer writes to a simple
// consumer, reporting whether it could. cat passes on a heredoc or a file
// unchanged, so "cat <<EOF | bash" and "cat x.sh | bash" hand bash that
// script.
func (w *astWalker) capturePipedStdin(
	stmt *syntax.Stmt,
	producer, consumer *syntax.CallExpr,
) bool {
	if content, ok := literalCommandOutput(producer); ok {
		w.recordStdin(consumer, content, ShellText{Parts: []TextPart{{Text: content}}})

		return true
	}

	if !isCommand(producer, "cat") {
		return false
	}

	info := collectRedirs(stmt)

	switch {
	case info.hasHeredoc && copiesStdinVerbatim(producer):
		w.recordStdin(consumer, info.heredocContent, catText(info.heredocText))

		if stmtHeredocExpands(stmt) {
			w.setUntrusted(consumer, "")
		}
	case info.inputPath != "" && copiesStdinVerbatim(producer):
		w.stdinFileByCall[consumer] = info.inputPath
	case len(producer.Args) == 2 && isLiteralWord(producer.Args[1]):
		file := wordToString(producer.Args[1])
		if file == "-" || strings.HasPrefix(file, "-") {
			return false
		}

		w.stdinFileByCall[consumer] = file
	default:
		return false
	}

	return true
}

// isCommand reports whether call runs the named program.
func isCommand(call *syntax.CallExpr, name string) bool {
	return call != nil && len(call.Args) > 0 && commandName(wordToString(call.Args[0])) == name
}

// callExprOf returns the CallExpr a statement runs, or nil if the statement is
// not a simple command.
func callExprOf(stmt *syntax.Stmt) *syntax.CallExpr {
	if stmt == nil {
		return nil
	}

	if call, ok := stmt.Cmd.(*syntax.CallExpr); ok {
		return call
	}

	return nil
}

// literalCommandOutput returns the text a simple echo/printf command writes to
// stdout, when it can be determined from literal arguments alone.
func literalCommandOutput(call *syntax.CallExpr) (string, bool) {
	// callExprOf returns nil for statements that are not a simple command (e.g.
	// a redirected block or subshell like "{ echo hi; } > out"), so guard
	// against a nil call to avoid a panic.
	if call == nil || len(call.Args) == 0 {
		return "", false
	}

	name := wordToString(call.Args[0])
	if name != echoProgram && name != printfBuiltin {
		return "", false
	}

	// Only capture when every argument is strictly literal. Expansions
	// (parameters, command/arithmetic substitution, globs) cannot be
	// reproduced here, so capturing would yield a message different from what
	// the command actually emits.
	args, ok := literalArgs(call.Args[1:])
	if !ok {
		return "", false
	}

	if name == echoProgram {
		return echoOutput(args)
	}

	return printfOutput(args) // name == "printf"
}

func (w *astWalker) literalRedirectOutput(call *syntax.CallExpr) (string, string, bool) {
	if call == nil || len(call.Args) == 0 {
		return "", "", false
	}

	if w.defined(wordToString(call.Args[0])) || w.state.pathChanged {
		return "", "", false
	}

	normalized, ok := literalCommandOutput(call)
	if !ok {
		return "", "", false
	}

	args, ok := literalArgs(call.Args[1:])
	if !ok {
		return "", "", false
	}

	switch wordToString(call.Args[0]) {
	case echoProgram:
		exact, ok := exactEchoOutput(args)

		return normalized, exact, ok
	case printfBuiltin:
		exact, ok := expandPrintf(args[0], args[1:])

		return normalized, exact, ok
	default:
		return "", "", false
	}
}

func heredocRedirectContent(info redirInfo, captured bool, emitted string) string {
	if captured {
		return emitted
	}

	return info.heredocContent
}

// literalArgs converts words to strings only when every word is strictly
// literal. It returns false as soon as any word contains a shell expansion.
func literalArgs(words []*syntax.Word) ([]string, bool) {
	args := make([]string, 0, len(words))

	for _, word := range words {
		if !isLiteralWord(word) {
			return nil, false
		}

		args = append(args, wordToString(word))
	}

	return args, true
}

// isLiteralWord reports whether a word consists solely of literal text - plain
// literals and single/double-quoted literals - with no shell expansions such as
// parameters, command/arithmetic substitution, or globbing.
func isLiteralWord(word *syntax.Word) bool {
	if word == nil {
		return false
	}

	for _, part := range word.Parts {
		switch p := part.(type) {
		case *syntax.Lit, *syntax.SglQuoted:
			// Literal text, no expansion.
		case *syntax.DblQuoted:
			if !allLiteralParts(p.Parts) {
				return false
			}
		default:
			return false
		}
	}

	return true
}

// allLiteralParts reports whether every part is a plain literal (no expansions),
// as found inside a double-quoted string.
func allLiteralParts(parts []syntax.WordPart) bool {
	for _, p := range parts {
		if _, ok := p.(*syntax.Lit); !ok {
			return false
		}
	}

	return true
}

// echoOutput returns the literal text content of an "echo args..." call. Only
// the leading run of echo flags (-n, -e, -E and combinations) is stripped; once
// a non-flag word appears, every remaining argument is literal, even if it
// starts with "-". It returns false when -e is present, since that enables
// backslash-escape interpretation which this helper does not perform - capturing
// the raw text would mis-validate the message. This is a best-effort capture for
// validation: it joins the arguments with spaces and omits the trailing newline
// echo would normally emit (callers trim surrounding whitespace anyway).
func echoOutput(args []string) (string, bool) {
	i := 0

	for i < len(args) {
		flag, ok := echoFlag(args[i])
		if !ok {
			break
		}

		if strings.ContainsRune(flag, 'e') {
			return "", false
		}

		i++
	}

	return strings.Join(args[i:], " "), true
}

func exactEchoOutput(args []string) (string, bool) {
	i, newline := 0, true

	for i < len(args) {
		flag, ok := echoFlag(args[i])
		if !ok {
			break
		}

		if strings.ContainsRune(flag, 'e') {
			return "", false
		}

		newline = newline && !strings.ContainsRune(flag, 'n')
		i++
	}

	output := strings.Join(args[i:], " ")
	if newline {
		output += "\n"
	}

	return output, true
}

// echoFlag reports whether arg is an echo option like -n, -e, -E, or -ne and
// returns its letters (without the leading dash) when so.
func echoFlag(arg string) (string, bool) {
	if len(arg) < 2 || arg[0] != '-' {
		return "", false
	}

	for _, c := range arg[1:] {
		if c != 'n' && c != 'e' && c != 'E' {
			return "", false
		}
	}

	return arg[1:], true
}

// printfOutput returns the text a simple "printf" call writes, for the forms
// used to build commit messages: a bare literal format, or a format whose only
// directives are %s (one string argument each) and %%. Backslash escapes in the
// format (\n, \t, \r, \\, \a, \b, \f, \v) are interpreted, so a multi-line
// message like "printf '%s\n\n%s\n' title body" is reconstructed correctly. A
// single trailing newline is dropped (callers trim surrounding whitespace
// anyway). It returns false for any other directive (e.g. %d, %q), an unknown
// escape, or a %s/argument count mismatch, so an uncertain capture falls back to
// a disk read rather than validating reconstructed-wrong bytes.
func printfOutput(args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}

	out, ok := expandPrintf(args[0], args[1:])
	if !ok {
		return "", false
	}

	return strings.TrimSuffix(out, "\n"), true
}

// expandPrintf reproduces a printf call's output for formats that use only %s
// and %% directives plus known backslash escapes. It returns false when the
// format contains any other directive, an unknown or trailing escape, a dangling
// "%", or when the number of %s directives does not equal len(args) - printf's
// format recycling and missing-argument behaviour are intentionally not
// reproduced, so such calls decline capture instead of guessing.
func expandPrintf(format string, args []string) (string, bool) {
	var b strings.Builder

	used := 0

	for i := 0; i < len(format); i++ {
		switch format[i] {
		case '\\':
			i++
			if i >= len(format) {
				return "", false
			}

			esc, ok := printfEscape(format[i])
			if !ok {
				return "", false
			}

			b.WriteByte(esc)
		case '%':
			i++
			if i >= len(format) {
				return "", false
			}

			ok := writePrintfVerb(&b, format[i], args, &used)
			if !ok {
				return "", false
			}
		default:
			b.WriteByte(format[i])
		}
	}

	if used != len(args) {
		return "", false
	}

	return b.String(), true
}

// writePrintfVerb handles the character after a "%" in a printf format. It
// supports "%%" (a literal percent) and "%s" (consuming the next argument),
// returning false for any other verb or when no argument remains for "%s".
func writePrintfVerb(b *strings.Builder, verb byte, args []string, used *int) bool {
	switch verb {
	case '%':
		b.WriteByte('%')

		return true
	case 's':
		if *used >= len(args) {
			return false
		}

		b.WriteString(args[*used])
		*used++

		return true
	default:
		return false
	}
}

// printfEscape interprets a backslash escape in a printf format string. It
// returns false for escapes this best-effort reproducer does not handle (e.g.
// octal or hex), so the caller can decline to capture rather than guess.
func printfEscape(c byte) (byte, bool) {
	switch c {
	case 'n':
		return '\n', true
	case 't':
		return '\t', true
	case 'r':
		return '\r', true
	case '\\':
		return '\\', true
	case 'a':
		return '\a', true
	case 'b':
		return '\b', true
	case 'f':
		return '\f', true
	case 'v':
		return '\v', true
	default:
		return 0, false
	}
}

// extractCommand extracts a command from a CallExpr node.
func (w *astWalker) extractCommand(call *syntax.CallExpr) {
	w.inLoop = w.outerLoop || w.loopCalls[call]
	w.loopStable = w.loopScopes[call]

	// The shell expands arguments before a prefix assignment takes effect.
	var argTexts map[string]ShellText
	if len(call.Args) > 1 {
		argTexts = w.argTexts(call.Args[1:])
	}

	var env map[string]EnvValue
	if len(call.Args) > 0 {
		env = w.envSnapshot(call)
	}

	w.extractAssigns(call)

	if len(call.Args) == 0 {
		return
	}

	// First word is the command name
	words := w.withoutEmptyPositional(call.Args)
	if len(words) == 0 {
		return
	}

	name, args, view := w.callWords(words)

	// The shell expands {git,commit,-m,x} into words before running anything.
	if braced := braceWords(words[0]); len(braced) > 0 && !w.positionalWord(words[0]) {
		name, args, view = braced[0], slices.Concat(braced[1:], args), braced[0]
	}

	if name == "" {
		return
	}

	seq := w.state.nextSeq()
	w.noteEvalSetup(call, seq)
	w.notePiped(call, seq)

	w.record(Command{
		Name: name,
		Args: args,
		Location: Location{
			Line:   call.Pos().Line(),
			Column: call.Pos().Col(),
			Seq:    seq,
		},
		Type:             CmdTypeSimple,
		WorkingDirectory: w.currentDir,
		DirUnknown:       w.dirUnknown,
		DirComputed:      w.dirComputed,
		Dynamic:          anyWordDynamic(call.Args),
		Stdin:            w.stdinByCall[call].content,
		heredoc:          w.stdinByCall[call].heredoc,
		StdinFile:        w.stdinFileByCall[call],
		startup:          prefixStartup(call),
		dynamicWords:     dynamicArgs(call.Args[1:]),
		written:          w.writtenArgs(call.Args[1:]),
		argTexts:         argTexts,
		stdinText:        prefixGaps(w.stdinByCall[call].text, call),
		env:              env,
		quoting:          argQuoting(call.Args[1:]),
		lookedUpDir:      w.lookupDir(name, words),
		unconditional:    w.commandUnconditional(call),
		isolated:         w.commandIsolated(call),
	}, w.depth, view)
}

// recordCommand stores cmd under the program it really runs, then follows
// what it launches: the command behind a launcher, a script handed to a shell,
// eval or an interpreter, a script file, a same-line alias or function, or a
// git alias. Without this, /usr/bin/git, env git, bash -c "git ...", ./x.sh
// or an alias would each hide a git command from every validator.
func (w *astWalker) recordCommand(cmd Command, depth int) {
	w.record(cmd, depth, "")
}

// record is recordCommand, with the glob view of a program word written on
// the command line.
func (w *astWalker) record(cmd Command, depth int, view string) {
	if !w.state.spend() {
		w.opaque(OpacityWorkBudget, safeName(commandName(cmd.Name)), "")

		return
	}

	cmd, detail := w.programWord(cmd, view)

	// Prose in interpreter code ("hint: run git commit") runs nothing.
	if w.literal && depth == w.depth && !literalCommand(cmd.Name) || w.proseGit(cmd, depth) {
		return
	}

	if detail != "" {
		w.opaque(OpacityUnresolvedWord, ProgramWordOperation, detail)
	}

	cmd, nested := w.resolveProgram(cmd)
	if cmd.Name == gitProgram {
		cmd = w.resolveGitArgs(cmd)
	}

	followed := cmd
	cmd.Args, cmd.SubstitutedArgs = storedArgs(cmd)

	w.defineAliases(cmd)

	if cmd.Vars == nil {
		cmd.Vars = w.varScope()
	}

	w.noteRecorded(cmd)
	w.commands = append(w.commands, cmd)
	w.trackShellState(cmd)
	w.forgetWritten(followed)
	w.extractFileWriteCommand(cmd, followed)

	l := w.launchedFrom(cmd, followed, w.callsSureFunc(cmd, depth))
	if detail != "" {
		l.files = withoutProgramFile(l.files, cmd.Invoked)
	}

	l.scripts = append(l.scripts, w.gitEnvScripts(cmd)...)
	l.files = append(l.files, w.pathScripts(cmd, l)...)
	l.files = withoutPartialArgs(l.files, followed)
	nested = append(nested, w.definitionScripts(followed)...)
	startup := w.startupScripts(cmd, followed.Args)

	if l.empty() && len(nested) == 0 && len(startup) == 0 {
		return
	}

	// Past the cap nothing more is followed, and the command fails closed:
	// what it launches cannot be shown to be safe.
	if depth >= maxLaunchDepth {
		w.opaque(OpacityDepthLimit, w.shownWord(cmd.Name), "")

		return
	}

	defer w.enter(cmd)()

	w.follow(cmd, l, depth+1, startup)

	for _, script := range nested {
		w.walkNested(script, cmd, depth+1)
	}
}

// walkNested walks a nested script. A function body whose arguments were
// split on the default IFS is unknown when IFS may differ, before the call
// or anywhere in the body: IFS=,; $1 with git,push runs git push.
func (w *astWalker) walkNested(script nestedScript, cmd Command, depth int) {
	untrusted := w.state.untrusted

	w.walkScript(
		script.text,
		cmd,
		depth,
		scriptWalk{name: script.name, scoped: script.scoped, forwarded: script.forward},
	)

	if script.splitArgs && (untrusted || w.state.untrusted) {
		w.opaque(OpacityUnresolvedArgs, w.shownWord(script.name), DetailArgsSplit)
	}
}

// pathScripts returns the script a bare program name runs when PATH finds it
// under the home directory, where a script written by one command can be run
// by name in the next. System directories are left alone: their scripts
// (brew, for one) run git as part of their own work.
func (w *astWalker) pathScripts(cmd Command, l launch) []scriptFile {
	_, isInterpreter := interpreters[cmd.Name]
	_, isLauncher := launchers[cmd.Name]

	if !l.empty() || strings.Contains(cmd.Invoked, "/") || cmd.Name == gitProgram ||
		cmd.Name == ghCLI || shellBuiltins[cmd.Name] || dataCommands[cmd.Name] ||
		isInterpreter || isLauncher || w.defined(cmd.Invoked) {
		return nil
	}

	path, ok := w.resolver.LookPath(cmd.Invoked)
	if !ok || !strings.HasPrefix(path, xdg.ExpandPathSilent("~")+string(filepath.Separator)) {
		return nil
	}

	return []scriptFile{{path: path, args: cmd.Args, withArgs: true}}
}

// literalCommand reports whether a name found in interpreter code runs
// something the parser tracks, rather than being a word of prose.
func literalCommand(name string) bool {
	_, isInterpreter := interpreters[name]
	_, isLauncher := launchers[name]

	return name == gitProgram || name == ghCLI || name == hubCLI ||
		strings.HasPrefix(name, "git-") || shells[name] || isInterpreter ||
		isLauncher || shellBuiltins[name]
}

// trackShellState follows how a command changes the shell: its directory
// (cd, pushd, popd) and the programs bare names run (hash -p, enable).
func (w *astWalker) trackShellState(cmd Command) {
	switch cmd.Name {
	case "shift":
		w.trackPositional(cmd)
	case cdBuiltin:
		defer w.syncDirVars()()

		w.dirConditional = !cmd.unconditional
		w.moveDir(cmd)
	case "pushd":
		defer w.syncDirVars()()

		w.dirConditional = !cmd.unconditional
		w.dirStack = append(w.dirStack, w.currentDir)
		w.dirStackUnknown = append(w.dirStackUnknown, w.dirUnknown)
		w.moveDir(cmd)
	case "popd":
		defer w.syncDirVars()()

		w.dirConditional = !cmd.unconditional
		if n := len(w.dirStack); n > 0 {
			w.currentDir, w.dirStack = w.dirStack[n-1], w.dirStack[:n-1]
			w.dirUnknown, w.dirStackUnknown = w.dirStackUnknown[n-1], w.dirStackUnknown[:n-1]
		} else {
			w.dirUnknown = true
		}
	case "hash":
		if slices.Contains(cmd.Args, "-p") {
			w.state.pathChanged = true
		}
	case "enable":
		w.state.pathChanged = true
	case unsetBuiltin, "unfunction", "unhash":
		w.forgetSureFuncs(cmd)
	case sourceBuiltin, dotBuiltin:
		// What the file defines or unsets is followed only when it can be read.
		for p := w; p != nil; p = p.parent {
			clear(p.sureFuncs)
		}
	case "shopt":
		if shoptChangesSourcePath(cmd.Args) {
			w.state.pathChanged = true
		}
	case setBuiltin:
		w.trackPositional(cmd)
		w.noteAllExport(cmd.Args)
		w.noteKeywordMode(cmd.Args)
	}

	if shells[cmd.Name] && shellSetsSourcePath(cmd.Args) {
		w.state.pathChanged = true
	}
}

func shoptChangesSourcePath(args []string) bool {
	changes := slices.ContainsFunc(args, func(arg string) bool {
		return strings.HasPrefix(arg, "-") &&
			(strings.Contains(arg[1:], "s") || strings.Contains(arg[1:], "u"))
	})

	return changes && slices.Contains(args, "sourcepath")
}

func shellSetsSourcePath(args []string) bool {
	for i, arg := range args {
		option := len(arg) > 1 && (arg[0] == '-' || arg[0] == '+')
		if option && arg[1:] == "O" && i+1 < len(args) && args[i+1] == "sourcepath" {
			return true
		}

		if option && arg[1:] == "Osourcepath" {
			return true
		}
	}

	return false
}

// changeDir moves the walker's directory, joining a relative target onto
// the current one. A target that cannot be resolved leaves it unknown.
func (w *astWalker) changeDir(target string) {
	target = w.expandName(target)

	switch {
	case target == "":
		w.currentDir, w.dirUnknown = "~", false
	case target == "-" || HasUnresolvedVars(target):
		w.dirUnknown = true
	case w.dirUnknown && !filepath.IsAbs(target) && !strings.HasPrefix(target, "~"):
	default:
		w.currentDir, w.dirUnknown = resolvePath(w.currentDir, target), false
	}
}

// changeDirTo moves the walker's directory to the operand of cd or pushd.
// An empty operand (cd "" or cd "$x" with x empty) leaves the shell where
// it is; no operand goes home. An unquoted expansion to nothing is no word,
// so the next one is the operand; when how it was quoted is not known, the
// directory is unknown.
func (w *astWalker) changeDirTo(cmd Command, args []string) {
	i := operandIndex(args)
	if i < 0 {
		w.changeDir("")

		return
	}

	target := args[i]
	if target == "" {
		return
	}

	if w.expandName(target) != "" {
		w.changeDir(target)

		return
	}

	switch cmd.quoting[target] &^ splitWord {
	case quotedWord:
	case unquotedWord:
		w.changeDirTo(cmd, slices.Delete(slices.Clone(args), i, i+1))
	default:
		w.dirUnknown = true
	}
}

// firstOperand returns the first argument that is not an option.
func firstOperand(args []string) string {
	if i := operandIndex(args); i >= 0 {
		return args[i]
	}

	return ""
}

// operandIndex returns the index of the first argument that is not an
// option, or -1.
func operandIndex(args []string) int {
	for i, arg := range args {
		if arg == "-" || !strings.HasPrefix(arg, "-") {
			return i
		}
	}

	return -1
}

// gitCommandVars are environment variables whose value git runs as a
// command line.
var gitCommandVars = strings.Fields(`GIT_EDITOR GIT_SEQUENCE_EDITOR GIT_SSH_COMMAND
	GIT_PAGER GIT_EXTERNAL_DIFF GIT_ASKPASS GIT_SSH GIT_PROXY_COMMAND`)

// gitEnvScripts returns the command lines a git command runs through
// variables assigned on the line, such as GIT_SEQUENCE_EDITOR.
func (w *astWalker) gitEnvScripts(cmd Command) []string {
	if cmd.Name != gitProgram {
		return nil
	}

	var scripts []string

	for _, name := range gitCommandVars {
		if value := w.assignments[name]; value != "" {
			scripts = append(scripts, value)
		}
	}

	return scripts
}

// extractDecl records assignments made by export, declare, local and
// readonly, and notes a changed PATH.
func (w *astWalker) extractDecl(decl *syntax.DeclClause) {
	w.noteExports(decl)
	w.distrustDecl(decl)
	changesNameref := declHasNameref(decl)

	for _, assign := range decl.Args {
		if assign.Name == nil {
			continue
		}

		if !changesNameref && w.forgetNamerefAssign(assign) {
			continue
		}

		if assign.Name.Value == pathVar {
			w.state.pathChanged = true
		}

		w.noteDynamic(assign)

		if elementAssign(assign) || assign.Array != nil || arrayDecl(decl) ||
			w.state.arrays[assign.Name.Value] {
			w.markArray(assign.Name.Value)
			w.forget(assign.Name.Value)

			continue
		}

		if assign.Value != nil && !assign.Append {
			w.assign(assign.Name.Value, wordToString(assign.Value))
		}

		w.forgetUnlessSafe(assign)
	}

	w.forgetCaseChanged(decl)
}

// noteDynamic records whether an assignment's value is known: one from
// command output, arithmetic or an append is not.
func (w *astWalker) noteDynamic(assign *syntax.Assign) {
	if assign.Name == nil {
		return
	}

	w.distrustSplitting(assign.Name.Value)

	if w.state.dynamicVars == nil {
		w.state.dynamicVars = make(map[string]bool)
	}

	w.state.dynamicVersion++

	// export NAME keeps whatever value NAME already holds.
	if assign.Naked {
		return
	}

	w.noteStartupDeferred(assign)

	if assign.Append || (assign.Value != nil && wordDynamic(assign.Value)) ||
		dynamicElements(assign.Array) {
		w.state.dynamicVars[assign.Name.Value] = true
		w.noteStartupPending(assign)

		return
	}

	delete(w.state.dynamicVars, assign.Name.Value)
}

// assign records a literal assignment.
func (w *astWalker) assign(name, value string) {
	w.distrustSplitting(name)

	if w.allExport {
		w.markExported(name, true)
	}

	w.assignments[name] = value
	w.scope = nil

	if w.shellAssigned == nil {
		w.shellAssigned = make(map[string]bool)
	}

	w.shellAssigned[name] = true

	delete(w.unknownVars, name)
	delete(w.startupUnset, name)

	if w.parent != nil {
		w.parent.forget(name)
	}
}

// varScope returns the variables as they stand now, for the command or
// write being recorded: a later assignment must not change what an earlier
// command named. The snapshot is shared until the variables change.
func (w *astWalker) varScope() *VarScope {
	if w.scope != nil && w.scopeDynamic == w.state.dynamicVersion {
		return w.scope
	}

	w.scope = &VarScope{
		Assignments: maps.Clone(w.assignments),
		DynamicVars: w.unknownDirVars(maps.Clone(w.state.dynamicVars)),
		unknown:     maps.Clone(w.unknownVars),
	}
	w.scopeDynamic = w.state.dynamicVersion

	return w.scope
}

// redirOutput is one file an output redirect opens.
type redirOutput struct {
	path             string
	op               WriteOp
	loc              Location
	dynamic          bool
	fromSubstitution bool
}

// redirInfo holds the output redirection and heredoc found on a statement.
// The output fields describe the last output redirect, where stdout ends
// up; earlierOutputs holds the ones before it, which the shell still opens
// (and truncates) before the command runs.
type redirInfo struct {
	earlierOutputs []redirOutput
	outputPath     string
	outputOp       WriteOp
	outputLoc      Location
	heredocContent string
	heredocText    ShellText
	heredocLoc     Location
	inputPath      string // file redirected to stdin (<)
	hasOutput      bool
	hasHeredoc     bool
	outputDynamic  bool // the target name comes from command output
	outputFromSub  bool // the entire target is one command substitution
	dynamicWrites  int  // output targets whose name comes from command output
}

// appendsOutput reports whether a redirect appends instead of truncating.
func appendsOutput(op syntax.RedirOperator) bool {
	switch op {
	case syntax.AppOut, syntax.AppClob, syntax.AppAll, syntax.AppAllClob, syntax.RdrInOut:
		return true
	default:
		return false
	}
}

// duplicatesDescriptor reports whether a >& redirect copies a descriptor
// (>&2, >&-) rather than writing a file (>&out.log).
func duplicatesDescriptor(word *syntax.Word) bool {
	target := wordToString(word)
	if target == "-" {
		return true
	}

	for _, r := range target {
		if r < '0' || r > '9' {
			return false
		}
	}

	return target != ""
}

// addOutput records an output redirect. The previous last one moves to
// earlierOutputs.
func (info *redirInfo) addOutput(redir *syntax.Redirect) {
	if redir.Op == syntax.DplOut && duplicatesDescriptor(redir.Word) {
		return
	}

	path := argWord(redir.Word)
	dynamic := wordDynamic(redir.Word)

	if path == "" && dynamic {
		path, _ = literalSubstitutionOutput(redir.Word)
	}

	if dynamic {
		info.dynamicWrites++
	}

	if path == "" && !dynamic {
		return
	}

	if info.hasOutput {
		info.earlierOutputs = append(info.earlierOutputs, redirOutput{
			path:             info.outputPath,
			op:               info.outputOp,
			loc:              info.outputLoc,
			dynamic:          info.outputDynamic,
			fromSubstitution: info.outputFromSub,
		})
	}

	info.outputPath = path
	info.outputDynamic = dynamic
	info.outputFromSub = soleSubstitution(redir.Word) != nil

	info.outputOp = WriteOpRedirect
	if appendsOutput(redir.Op) {
		info.outputOp = WriteOpAppend
	}

	info.outputLoc = Location{Line: redir.Pos().Line(), Column: redir.Pos().Col()}
	info.hasOutput = true
}

// literalSubstitutionOutput returns the filename produced by a redirect whose
// entire target is one literal echo/printf substitution. A shell removes all
// trailing newlines from command substitution output.
func literalSubstitutionOutput(word *syntax.Word) (string, bool) {
	sub := soleSubstitution(word)
	if sub == nil {
		return "", false
	}

	out, ok := literalCommandOutput(plainCall(sub))
	if !ok {
		return "", false
	}

	out = strings.TrimRight(out, "\n")

	return out, out != ""
}

// collectRedirs gathers output redirection and heredoc details from a statement.
func collectRedirs(stmt *syntax.Stmt) redirInfo {
	var info redirInfo

	for _, redir := range stmt.Redirs {
		switch redir.Op {
		case syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.AppClob, syntax.RdrAll,
			syntax.RdrAllClob, syntax.AppAll, syntax.AppAllClob, syntax.RdrInOut, syntax.DplOut:
			info.addOutput(redir)
		case syntax.Hdoc, syntax.DashHdoc, syntax.WordHdoc:
			info.heredocText = heredocText(redir)

			switch {
			case redir.Op == syntax.WordHdoc:
				// A here-string feeds its word, plus a newline, to stdin.
				info.heredocContent = wordToString(redir.Word) + "\n"
			case redir.Hdoc != nil:
				// Extract heredoc content from Hdoc field (may be empty).
				info.heredocContent = wordToString(redir.Hdoc)
			}
			// Mark as heredoc even if content is empty.
			info.heredocLoc = Location{Line: redir.Pos().Line(), Column: redir.Pos().Col()}
			info.hasHeredoc = true
		case syntax.RdrIn:
			info.inputPath = argWord(redir.Word)
			if wordDynamic(redir.Word) {
				info.inputPath = substitutedInput
			}
		default:
			// Other redirection operators are not relevant here.
		}
	}

	return info
}

// extractRedirect extracts file write operations and stdin content from redirections.
func (w *astWalker) extractRedirect(stmt *syntax.Stmt) {
	if stmt.Redirs == nil {
		return
	}

	defer w.markCertainty(stmt, len(w.fileWrites))

	info := collectRedirs(stmt)
	w.dynamicWrites += info.dynamicWrites

	// A redirect happens as its command starts, before any later command.
	seq := w.state.nextSeq()
	info.outputLoc.Seq, info.heredocLoc.Seq = seq, seq

	if info.dynamicWrites > 0 {
		w.dynamicWriteLocs = append(w.dynamicWriteLocs, Location{
			Line:   stmt.Pos().Line(),
			Column: stmt.Pos().Col(),
			Seq:    seq,
		})
	}

	// A heredoc always feeds the command's stdin, regardless of any output
	// redirection on the same statement. Record it so validators can inspect
	// stdin-fed content (e.g. "git commit -F - <<EOF ... EOF >/dev/null").
	if info.hasHeredoc {
		if call := callExprOf(stmt); call != nil {
			w.recordStdin(call, info.heredocContent, info.heredocText)
		}
	}

	if info.inputPath != "" {
		if call := callExprOf(stmt); call != nil {
			w.stdinFileByCall[call] = info.inputPath
		}
	}

	for _, out := range info.earlierOutputs {
		out.loc.Seq = seq
		w.fileWrites = append(w.fileWrites, FileWrite{
			Path:                   out.path,
			Dynamic:                out.dynamic,
			Operation:              out.op,
			Location:               out.loc,
			WorkingDirectory:       w.currentDir,
			DirUnknown:             w.dirUnknown,
			Vars:                   w.varScope(),
			targetFromSubstitution: out.fromSubstitution,
		})
	}

	switch {
	case info.hasOutput && info.hasHeredoc:
		// Output redirection combined with a heredoc. The heredoc body equals the
		// file bytes only when it is an overwrite (">", not ">>") and the command
		// copies stdin to stdout verbatim (cat). A transforming command such as
		// "grep foo > f <<EOF" writes filtered output, not the heredoc body, so
		// that content must not be treated as captured.
		copies := copiesStdinVerbatim(callExprOf(stmt)) &&
			!w.defined("cat") && !w.state.pathChanged
		emitted, gap := w.resolveText(info.heredocText).Value()
		captured := info.outputOp == WriteOpRedirect && copies && gap == ""

		w.fileWrites = append(w.fileWrites, FileWrite{
			Path:                   info.outputPath,
			Dynamic:                info.outputDynamic,
			Operation:              WriteOpHeredoc,
			Content:                heredocRedirectContent(info, captured, emitted),
			ContentCaptured:        captured,
			emittedContent:         emitted,
			emittedContentCaptured: copies && gap == "",
			emittedContentAppended: info.outputOp == WriteOpAppend,
			Location:               info.heredocLoc,
			WorkingDirectory:       w.currentDir,
			DirUnknown:             w.dirUnknown,
			Vars:                   w.varScope(),
			targetFromSubstitution: info.outputFromSub,
		})
	case info.hasOutput:
		// Just output redirection without heredoc. A literal overwrite's output
		// is captured into RedirectContent for inline commit-message recovery
		// (e.g. printf '%s' msg > "$MSG"; git commit -F "$MSG"), but never into
		// Content: Content flows to the dispatcher's synthetic file-write
		// validation, which would lint partial bytes (e.g. "echo 'x' > foo.go"
		// tripping gofumpt).
		fw := FileWrite{
			Path:                   info.outputPath,
			Dynamic:                info.outputDynamic,
			Operation:              info.outputOp,
			Location:               info.outputLoc,
			WorkingDirectory:       w.currentDir,
			DirUnknown:             w.dirUnknown,
			Vars:                   w.varScope(),
			targetFromSubstitution: info.outputFromSub,
		}

		if content, exact, ok := w.literalRedirectOutput(callExprOf(stmt)); ok {
			fw.emittedContent = exact
			fw.emittedContentCaptured = true
			fw.emittedContentAppended = info.outputOp == WriteOpAppend

			if info.outputOp == WriteOpRedirect {
				fw.RedirectContent = content
				fw.RedirectContentCaptured = true
			}
		}

		w.fileWrites = append(w.fileWrites, fw)
	}
}

// copiesStdinVerbatim reports whether the command copies its stdin to stdout
// unchanged, so that a heredoc fed to it becomes the exact redirected output.
// Only "cat" (reading stdin implicitly) or "cat -" (reading stdin once) qualify.
// "cat file", "cat -n", "cat - -" (stdin emitted more than once), and
// transforming commands (grep, sed, ...) do not.
func copiesStdinVerbatim(call *syntax.CallExpr) bool {
	if call == nil || len(call.Args) == 0 {
		return false
	}

	if wordToString(call.Args[0]) != "cat" {
		return false
	}

	switch rest := call.Args[1:]; len(rest) {
	case 0:
		return true // "cat"
	case 1:
		return wordToString(rest[0]) == "-" // "cat -"
	default:
		return false // "cat - -", "cat file", ...
	}
}

// extractAssigns records NAME=value assignments carried by a call, whether the
// call is a bare assignment or a command with assignment prefixes. Appends
// (NAME+=value) and naked assignments carry no complete value, so they are
// skipped rather than recorded with a partial one.
func (w *astWalker) extractAssigns(call *syntax.CallExpr) {
	commandOnly := len(call.Args) > 0 && !w.keepsPrefix(w.commandWord(call.Args[0]))

	for _, assign := range call.Assigns {
		if w.skipAssign(assign, commandOnly) {
			continue
		}

		w.noteDynamic(assign)

		if assign.Name == nil || assign.Append || assign.Naked {
			continue
		}

		if assign.Name.Value == pathVar {
			w.state.pathChanged = true
		}

		if elementAssign(assign) || (assign.Array == nil && w.state.arrays[assign.Name.Value]) {
			w.markArray(assign.Name.Value)
			w.forget(assign.Name.Value)

			continue
		}

		switch {
		case assign.Value != nil || assign.Array == nil:
			w.assign(assign.Name.Value, wordToString(assign.Value))
		case assign.Array != nil:
			// An array is kept as its elements joined by spaces, which is what
			// "${NAME[@]}" expands to as separate words.
			elems := make([]string, 0, len(assign.Array.Elems))
			for _, elem := range assign.Array.Elems {
				elems = append(elems, wordToString(elem.Value))
			}

			w.assign(assign.Name.Value, strings.Join(elems, " "))
			w.markArray(assign.Name.Value)
		}

		w.forgetUnlessSafe(assign)
	}
}

func (w *astWalker) skipAssign(assign *syntax.Assign, commandOnly bool) bool {
	return commandOnly && assign.Name != nil && startupVars[assign.Name.Value] ||
		w.forgetNamerefAssign(assign)
}

// extractFileWriteCommand records the files a program writes. followed is
// the command before its substitution marks were removed: a target built
// from command output is unknown, in full or in part.
func (w *astWalker) extractFileWriteCommand(cmd, followed Command) {
	write := writesOf(followed)
	if write.op == WriteOpNone {
		return
	}

	base := FileWrite{
		Operation:        write.op,
		Source:           cmd.Name,
		Location:         cmd.Location,
		WorkingDirectory: cmd.WorkingDirectory,
		DirUnknown:       cmd.DirUnknown,
		Vars:             cmd.Vars,
		sourceArgs:       slices.Clone(followed.Args),
	}

	// Each tee target needs its own syntax check. Piped fragments do not
	// represent a complete heredoc and must stay out of file validators.
	if write.op == WriteOpTee && cmd.heredoc != nil {
		base.Content = wordToString(cmd.heredoc)
	}

	computed := placesIntoDirs[write.op] && splitsSubstitution(followed)

	for _, target := range write.targets {
		path := strings.ReplaceAll(target, unresolvedWord, "")
		if path == "" {
			computed = computed || marked(target)

			continue
		}

		fw := base
		fw.Path = path
		fw.Dynamic = marked(target) || w.namesDynamicVar(target)
		w.fileWrites = append(w.fileWrites, fw)
	}

	if write.unknown || computed {
		fw := base
		fw.TargetUnknown = true

		if !computed {
			fw.Scope = w.writeScope(cmd, write)
		}

		w.fileWrites = append(w.fileWrites, fw)
	}
}

// extractTeeTargets extracts file targets from tee command arguments.
func extractTeeTargets(args []string) []string {
	targets := make([]string, 0)

	// Skip flags (starting with -)
	for _, arg := range args {
		if len(arg) > 0 && arg[0] != '-' {
			targets = append(targets, arg)
		}
	}

	return targets
}
