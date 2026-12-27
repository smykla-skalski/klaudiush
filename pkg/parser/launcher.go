package parser

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	// maxLaunchDepth bounds how many launchers, scripts and aliases are
	// followed from one command, so pathological nesting cannot recurse
	// without limit. Anything deeper marks the parse truncated, which fails
	// closed.
	maxLaunchDepth = 8
	// maxParseWork caps the commands and scripts one parse follows, so fan-out
	// cannot push the hook past its timeout. Anything past it fails closed.
	maxParseWork = 2000
	// endOfOptions ends a command's options; what follows is an operand.
	endOfOptions = "--"
	// pathVar is the variable that decides what a bare program name runs.
	pathVar = "PATH"
)

// launch lists what a command runs besides itself.
type launch struct {
	commands    []Command    // run directly (env git, find -exec git)
	scripts     []string     // shell command lines (bash -c, eval, su -c)
	files       []scriptFile // files run as scripts (bash x.sh, ./x.sh, source x)
	code        []string     // interpreter source scanned for commands (python -c)
	entrypoints []Command
	// stdinProgram marks an interpreter told by a lone - to read its program
	// from stdin (python3 - args), which must then be visible.
	stdinProgram bool
}

// empty reports whether the command launches nothing to follow.
func (l launch) empty() bool {
	return len(l.commands) == 0 && len(l.scripts) == 0 && len(l.files) == 0 &&
		len(l.code) == 0 && len(l.entrypoints) == 0
}

// scriptFile is a file a command runs. args are its positional parameters
// when withArgs is set: the arguments the command passes after the file.
type scriptFile struct {
	path        string
	interpreter bool // run by a language interpreter rather than a shell
	// explicit marks a file the command itself names to run. One that cannot
	// be read then fails closed; a script only found on PATH does not.
	explicit bool
	args     []string
	withArgs bool
}

// launcher describes how a command that runs another command lays out its
// arguments, so the launched command can be found without running anything.
type launcher struct {
	valueFlags  []string // take the next argument as their value
	scriptFlags []string // take a shell command line as their value (su -c)
	stopFlags   []string // make the launcher run nothing (command -v, sudo -l)
	operands    int      // operands before the command (timeout's duration)
	assignments bool     // NAME=value operands before the command (env)
	noCommand   bool     // runs only what a script flag hands it (su)
	joined      bool     // also runs its operands as one command line (watch)
	stdinArgs   bool     // appends or substitutes stdin into the command (xargs)
	shortValues string   // short options that take a value inside a cluster (-0I)
}

// launchers are the commands that run another command named in their
// arguments. Each would otherwise hide what it runs from every validator.
var launchers = map[string]launcher{
	"builtin":    {},
	"busybox":    {},
	"caffeinate": {valueFlags: strings.Fields("-t -w")},
	"chronic":    {},
	"command":    {stopFlags: strings.Fields("-v -V")},
	"doas":       {valueFlags: strings.Fields("-u -C"), stopFlags: strings.Fields("-L")},
	"env": {
		valueFlags:  strings.Fields("-u -C --unset --chdir"),
		scriptFlags: strings.Fields("-S --split-string"),
		assignments: true,
	},
	execBuiltin: {valueFlags: strings.Fields("-a")},
	"flock": {
		valueFlags:  strings.Fields("-w -E --timeout --conflict-exit-code"),
		scriptFlags: strings.Fields("-c --command"),
		operands:    1,
	},
	"ionice": {
		valueFlags: strings.Fields("-c -n --class --classdata"),
		stopFlags:  strings.Fields("-p -P -u --pid --pgid --uid"),
	},
	"nice":   {valueFlags: strings.Fields("-n --adjustment")},
	"nohup":  {},
	"setsid": {},
	"stdbuf": {valueFlags: strings.Fields("-i -o -e --input --output --error")},
	"su": {
		valueFlags:  strings.Fields("-s -g -G --shell --group --supp-group"),
		scriptFlags: strings.Fields("-c --command --session-command"),
		noCommand:   true,
	},
	"sudo": {
		valueFlags: strings.Fields(`-u -g -C -D -h -p -r -t -T -U -R --user --group
			--close-from --chdir --host --prompt --role --type --command-timeout
			--other-user --chroot`),
		stopFlags: strings.Fields(
			"-e -l -v -V -K --edit --list --validate --version --remove-timestamp",
		),
	},
	"time":     {valueFlags: strings.Fields("-o -f --output --format")},
	"timeout":  {valueFlags: strings.Fields("-s -k --signal --kill-after"), operands: 1},
	"unbuffer": {},
	"watch":    {valueFlags: strings.Fields("-n --interval"), joined: true},
	"xargs": {
		valueFlags: strings.Fields(`-n -I -L -P -d -E -s -a --max-args --max-procs
			--delimiter --max-chars --arg-file --process-slot-var`),
		shortValues: xargsShortValues,
		stdinArgs:   true,
	},
}

// shells run a command line handed to them after -c, a script file, or stdin.
var shells = nameSet(`ash bash dash ksh mksh sh zsh csh tcsh fish rbash yash posh
	oksh loksh nu elvish xonsh`)

// shellValueFlags are shell options that take the next argument as their value.
var shellValueFlags = strings.Fields("-o +o -O +O --rcfile --init-file --emulate")

// interpreter describes how a language interpreter takes inline code.
type interpreter struct {
	codeFlags  []string // take the program source as their value (python -c)
	valueFlags []string // take the next argument as their value
	stopFlags  []string // run something other than a script file (python -m)
	fileFlags  []string // take a script file as their value (awk -f)
	shellLike  bool     // the source is itself a command line (pwsh)
	codeFirst  bool     // the first operand is source, not a file (awk)
	wordFlags  bool     // options are whole words (-Command), never letter clusters
	dashStdin  bool     // a lone - reads the program from stdin; later operands are its arguments
}

// codeFlag reports whether arg takes the program source, and the source
// when it is attached to the flag.
func (spec interpreter) codeFlag(arg string) (value string, attached, ok bool) {
	if spec.wordFlags {
		return "", false, slices.Contains(spec.codeFlags, strings.ToLower(arg))
	}

	return flagValue(arg, spec.codeFlags)
}

// awkInterpreter runs its first operand as a program, or the file given to
// -f. system(), print | "cmd" and getline from a command all run commands.
var awkInterpreter = interpreter{
	valueFlags: strings.Fields("-F -v"),
	fileFlags:  strings.Fields("-f"),
	codeFirst:  true,
}

var (
	pythonInterpreter = interpreter{
		codeFlags:  strings.Fields("-c"),
		valueFlags: strings.Fields("-W -X"),
		stopFlags:  strings.Fields("-m"),
		dashStdin:  true,
	}
	nodeInterpreter = interpreter{
		codeFlags:  strings.Fields("-e -p --eval --print"),
		valueFlags: strings.Fields("-r --require --import --loader"),
		dashStdin:  true,
	}
	pwshInterpreter = interpreter{
		codeFlags: strings.Fields("-c -command"),
		shellLike: true,
		wordFlags: true,
	}
)

// interpreters run program source that can start a git command itself.
var interpreters = map[string]interpreter{
	"awk":    awkInterpreter,
	"bun":    {codeFlags: strings.Fields("-e --eval -p --print")},
	"gawk":   awkInterpreter,
	"mawk":   awkInterpreter,
	"nawk":   awkInterpreter,
	"deno":   {codeFlags: strings.Fields("eval")},
	"lua":    {codeFlags: strings.Fields("-e"), dashStdin: true},
	"node":   nodeInterpreter,
	"nodejs": nodeInterpreter,
	"osascript": {
		codeFlags:  strings.Fields("-e"),
		valueFlags: strings.Fields("-l -s"),
		dashStdin:  true,
	},
	"perl": {
		codeFlags:  strings.Fields("-e -E"),
		valueFlags: strings.Fields("-M -I"),
		dashStdin:  true,
	},
	"php":        {codeFlags: strings.Fields("-r"), valueFlags: strings.Fields("-c -d -z")},
	"powershell": pwshInterpreter,
	"pwsh":       pwshInterpreter,
	"python":     pythonInterpreter,
	"python2":    pythonInterpreter,
	"python3":    pythonInterpreter,
	"rscript":    {codeFlags: strings.Fields("-e"), dashStdin: true},
	"ruby": {
		codeFlags:  strings.Fields("-e"),
		valueFlags: strings.Fields("-r -I"),
		dashStdin:  true,
	},
	"ts-node": {codeFlags: strings.Fields("-e --eval")},
	"tsx":     {codeFlags: strings.Fields("-e --eval")},
}

// assignmentPattern matches a NAME=value operand.
var assignmentPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// commandName returns the program a command word runs. A shell drops
// unquoted backslashes (\git only skips alias lookup), a path such as
// /usr/bin/git or ./git runs the program named by its last element, a flake
// reference such as nixpkgs#git names its package, and case is folded because
// macOS finds git for GIT on its case-insensitive filesystem.
func commandName(word string) string {
	name := word
	if strings.Contains(name, `\`) {
		name = unescape(name)
	}

	if strings.Contains(name, "/") && name != "/" {
		name = path.Base(name)
	}

	if i := strings.LastIndexByte(name, '#'); i >= 0 && i < len(name)-1 {
		name = name[i+1:]
	}

	return strings.ToLower(name)
}

// unescape drops backslash escapes, keeping the escaped character.
func unescape(s string) string {
	var b strings.Builder

	escaped := false

	for _, r := range s {
		if r == '\\' && !escaped {
			escaped = true

			continue
		}

		escaped = false

		b.WriteRune(r)
	}

	return b.String()
}

// launched returns what cmd runs besides itself.
func launched(cmd Command) launch {
	if l, ok := knownLaunch(cmd); ok {
		return l
	}

	var l launch
	if runsArguments(cmd) {
		l = scanLaunch(cmd)
	}

	// A program given by path may be a script whose commands would otherwise
	// run unseen.
	if strings.Contains(cmd.Invoked, "/") {
		l.files = append(l.files, scriptFile{
			path: cmd.Invoked, explicit: true, args: cmd.Args, withArgs: true,
		})
	}

	return l
}

// functionLaunch returns what a call to a function defined on the line runs
// besides its body. The body is followed with the call's arguments, so they
// are not scanned for a command line the way an unknown program's are.
func functionLaunch(cmd Command) launch {
	l, _ := knownLaunch(cmd)

	return l
}

// knownLaunch returns what a program klaudiush knows runs: git, gh, shells,
// launchers, interpreters and the commands that only handle data. It
// reports false for any other program.
func knownLaunch(cmd Command) (launch, bool) {
	if l, ok := launchedBy(cmd); ok {
		return l, true
	}

	if spec, ok := launchers[cmd.Name]; ok {
		return launcherLaunch(cmd, spec), true
	}

	if spec, ok := interpreters[cmd.Name]; ok {
		return interpreterLaunch(cmd, spec), true
	}

	return launch{}, dataCommands[cmd.Name]
}

// launchedBy handles the programs with their own way of running commands.
func launchedBy(cmd Command) (launch, bool) {
	switch {
	case cmd.Name == gitProgram:
		return gitLaunch(cmd), true
	case cmd.Name == ghCLI:
		return launch{}, true
	case shells[cmd.Name]:
		return shellLaunch(cmd), true
	case cmd.Name == evalBuiltin:
		return launch{scripts: []string{strings.Join(cmd.Args, " ")}}, true
	case cmd.Name == sourceBuiltin || cmd.Name == dotBuiltin:
		return launch{}, true
	case cmd.Name == "find":
		return launch{commands: findExecCommands(cmd)}, true
	case cmd.Name == trapBuiltin:
		// trap 'command line' SIGNAL... runs the line when the signal comes.
		if operand := firstOperand(cmd.Args); operand != "" && operand != "-" {
			return launch{scripts: []string{operand}}, true
		}

		return launch{}, true
	case editors[cmd.Name]:
		return launch{scripts: editorShellCommands(cmd.Args)}, true
	case makers[cmd.Name]:
		return launch{scripts: stdinRecipes(cmd)}, true
	default:
		return launch{}, false
	}
}

// editors run a shell command given as "-c '!cmd'" or "+!cmd".
var editors = nameSet("vim vi nvim ex view gvim mvim")

// editorShellCommands returns the command lines an editor's -c, --cmd and
// + arguments run through ! (vim -es -c '!git commit').
func editorShellCommands(args []string) []string {
	var scripts []string

	for i, arg := range args {
		var command string

		switch {
		case (arg == "-c" || arg == "--cmd") && i+1 < len(args):
			command = args[i+1]
		case strings.HasPrefix(arg, "+"):
			command = arg[1:]
		default:
			continue
		}

		if line, ok := strings.CutPrefix(strings.TrimLeft(command, ": "), "!"); ok {
			scripts = append(scripts, line)
		}
	}

	return scripts
}

var (
	// makers run recipe lines as shell commands.
	makers = nameSet("make gmake")
	// makefileFlags name the makefile to read.
	makefileFlags = nameSet("-f --file --makefile")
)

// stdinRecipes returns the recipe lines of a makefile read from stdin
// (make -f -), which run as shell commands.
func stdinRecipes(cmd Command) []string {
	fromStdin := false

	for i, arg := range cmd.Args {
		switch {
		case makefileFlags[arg] && i+1 < len(cmd.Args):
			fromStdin = fromStdin || cmd.Args[i+1] == "-" || cmd.Args[i+1] == devStdin
		case arg == "-f-" || arg == "--file=-":
			fromStdin = true
		}
	}

	if !fromStdin {
		return nil
	}

	var recipes []string

	for line := range strings.Lines(cmd.Stdin) {
		if recipe, ok := strings.CutPrefix(line, "\t"); ok {
			recipes = append(recipes, strings.TrimLeft(recipe, "@-+"))
		}
	}

	return recipes
}

// gitShellConfigKeys are git settings whose value git runs as a command.
var gitShellConfigKeys = nameSet(`core.editor core.pager core.sshcommand
	core.fsmonitor sequence.editor diff.external gpg.program credential.helper
	core.askpass`)

// gitLaunch returns the command lines git itself runs: shell-valued -c
// settings, rebase --exec, submodule foreach, bisect run and difftool
// --extcmd.
func gitLaunch(cmd Command) launch {
	var l launch

	idx := gitSubcommandIndex(cmd.Args)
	globals := cmd.Args

	if idx >= 0 {
		globals = cmd.Args[:idx]
	}

	for i, arg := range globals {
		setting, found := strings.CutPrefix(arg, flagLowerC)
		if arg == flagLowerC && i+1 < len(globals) {
			setting, found = globals[i+1], true
		}

		key, value, ok := strings.Cut(setting, "=")
		if found && ok && isGitShellSetting(strings.ToLower(key)) {
			l.scripts = append(l.scripts, strings.TrimPrefix(value, "!"))
		}
	}

	if idx < 0 {
		return l
	}

	sub, rest := cmd.Args[idx], cmd.Args[idx+1:]

	switch sub {
	case "rebase":
		l.scripts = append(l.scripts, optionValues(rest, "-x", "--exec")...)
	case "difftool", "mergetool":
		l.scripts = append(l.scripts, optionValues(rest, "-x", "--extcmd")...)
	case "submodule":
		if i := slices.Index(rest, "foreach"); i >= 0 {
			l.scripts = append(l.scripts, strings.Join(skipOptions(rest[i+1:]), " "))
		}
	case "bisect":
		if len(rest) > 1 && rest[0] == "run" {
			l.commands = append(l.commands, childCommand(cmd, rest[1], rest[2:]))
		}
	}

	return l
}

// isGitShellSetting reports whether a git setting's value runs as a command.
func isGitShellSetting(key string) bool {
	return gitShellConfigKeys[key] || strings.HasSuffix(key, ".textconv") ||
		(strings.HasPrefix(key, "filter.") && !strings.HasSuffix(key, ".required")) ||
		(strings.HasPrefix(key, "merge.") && strings.HasSuffix(key, ".driver"))
}

// optionValues returns the values of an option given as "-x v", "--exec v",
// "-xv" or "--exec=v".
func optionValues(args []string, short, long string) []string {
	var values []string

	for i, arg := range args {
		switch {
		case (arg == short || arg == long) && i+1 < len(args):
			values = append(values, args[i+1])
		case strings.HasPrefix(arg, long+"="):
			values = append(values, strings.TrimPrefix(arg, long+"="))
		case strings.HasPrefix(arg, short) && len(arg) > len(short):
			values = append(values, arg[len(short):])
		}
	}

	return values
}

// skipOptions drops the leading options of an argument list.
func skipOptions(args []string) []string {
	for i, arg := range args {
		if !strings.HasPrefix(arg, "-") {
			return args[i:]
		}
	}

	return nil
}

// launcherLaunch returns what a known launcher runs.
func launcherLaunch(cmd Command, spec launcher) launch {
	l := launch{scripts: scriptFlagValues(spec, cmd.Args)}

	if spec.noCommand {
		return l
	}

	idx, ok := commandIndex(spec, cmd.Args)
	if !ok {
		return l
	}

	if spec.joined {
		l.scripts = append(l.scripts, strings.Join(cmd.Args[idx:], " "))
	}

	child := childCommand(cmd, cmd.Args[idx], cmd.Args[idx+1:])
	if spec.assignments {
		child = withEnvUnset(child, cmd.Args[:idx])
		child = withEnvOperands(child, cmd, cmd.Args[:idx])
	}

	if cmd.Name == execBuiltin {
		child.loginArgv0 = execLogin(cmd.Args[:idx])
	}

	l.commands = []Command{child}

	if spec.stdinArgs {
		replace, fromFile := xargsInput(cmd.Args[:idx])

		switch {
		case cmd.Stdin != "" && !fromFile:
			l.commands = xargsCommands(child, cmd.Stdin, replace)
		case replace == "":
			child.Args = append(slices.Clone(child.Args), findPath)
			l.commands = []Command{child}
		case replace != findPath:
			l.commands = []Command{withUnknownInput(child, replace)}
		}
	}

	return l
}

// commandIndex finds the launched command among a launcher's arguments.
func commandIndex(spec launcher, args []string) (int, bool) {
	operands := spec.operands

	for i := 0; i < len(args); i++ {
		arg := args[i]

		switch {
		case arg == endOfOptions:
			return operandsEnd(spec, args, i+1, operands)
		case slices.Contains(spec.stopFlags, arg):
			return 0, false
		case slices.Contains(spec.valueFlags, arg), slices.Contains(spec.scriptFlags, arg):
			i++
		case strings.HasPrefix(arg, "-"):
			// A flag, with any value attached (-uroot, --user=root).
			if spec.shortValues != "" && shortTakesNext(arg, spec.shortValues) {
				i++
			}
		case spec.assignments && assignmentPattern.MatchString(arg):
		case spec.assignments && arg == unresolvedWord:
		case operands > 0:
			operands--
		default:
			return i, true
		}
	}

	return 0, false
}

// scriptFlagValues returns the command lines passed to a launcher's script
// flags, as "-c line" or "--command=line".
func scriptFlagValues(spec launcher, args []string) []string {
	var scripts []string

	for i, arg := range args {
		value, attached, ok := flagValue(arg, spec.scriptFlags)

		switch {
		case ok && attached:
			scripts = append(scripts, value)
		case ok && i+1 < len(args):
			scripts = append(scripts, args[i+1])
		}
	}

	return scripts
}

// flagValue matches arg against flags that take a value, in every form a
// program accepts: separate ("-c" "code"), long attached ("--command=code"),
// short attached ("-ccode") and clustered with other flags ("-lc" "code",
// "-pe" "code"). A match with attached false means the value is the next
// argument.
func flagValue(arg string, flags []string) (value string, attached, ok bool) {
	if slices.Contains(flags, arg) || slices.Contains(flags, strings.ToLower(arg)) {
		return "", false, true
	}

	var letters strings.Builder

	for _, flag := range flags {
		if long, isLong := strings.CutPrefix(flag, "--"); isLong {
			if v, found := strings.CutPrefix(arg, "--"+long+"="); found {
				return v, true, true
			}

			continue
		}

		if len(flag) == len("-c") && flag[0] == '-' {
			letters.WriteByte(flag[1])
		}
	}

	if letters.Len() == 0 || len(arg) < len("-cx") || arg[0] != '-' || arg[1] == '-' {
		return "", false, false
	}

	cluster := arg[1:]

	for i := range len(cluster) {
		if !strings.ContainsRune(letters.String(), rune(cluster[i])) {
			continue
		}

		rest := cluster[i+1:]

		switch {
		case rest == "":
			return "", false, true
		case strings.Trim(rest, letters.String()) == "":
			// More value flags follow in the cluster; the last one takes it.
		default:
			return rest, true, true
		}
	}

	return "", false, false
}

// hasAttachedValue reports whether arg is a short value flag carrying its
// value, such as perl's -Mstrict, so it is not read as a cluster.
func hasAttachedValue(arg string, flags []string) bool {
	for _, flag := range flags {
		if len(flag) == len("-c") && len(arg) > len(flag) && strings.HasPrefix(arg, flag) {
			return true
		}
	}

	return false
}

// xargsShortValues are the short xargs options that take a value: the
// rest of their cluster, or the next argument when they end it.
const xargsShortValues = "adEIJLnPRsS"

// xargsShortOptional are the short xargs options that take a value only
// when it is attached (-i{}, -e, -l1).
const xargsShortOptional = "eil"

// shortTakesNext reports a short option cluster (-0I, -tn) whose first
// option taking a value ends it, so its value is the next argument. An
// option whose value is optional takes the rest of the cluster instead.
func shortTakesNext(arg, values string) bool {
	if strings.HasPrefix(arg, "--") || len(arg) < len("-x") {
		return false
	}

	for j := 1; j < len(arg); j++ {
		switch {
		case strings.IndexByte(values, arg[j]) >= 0:
			return j == len(arg)-1
		case strings.IndexByte(xargsShortOptional, arg[j]) >= 0:
			return false
		}
	}

	return false
}

// xargsInput reads the options before the command xargs runs: the replace
// string it substitutes each input into (-I R, -iR, -i, --replace[=R]), and
// whether the input comes from a file (-a, --arg-file) rather than stdin.
func xargsInput(args []string) (replace string, fromFile bool) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		name, value, attached := strings.Cut(arg, "=")

		switch {
		case name == "--replace":
			replace = findPath
			if attached && value != "" {
				replace = value
			}
		case name == "--arg-file":
			fromFile = true
			i += xargsSeparateValue(arg, attached)
		case strings.HasPrefix(arg, "--"):
			i += xargsSeparateValue(arg, attached)
		case !strings.HasPrefix(arg, "-"):
		default:
			letter, value, next := xargsShortOption(arg)
			if next && i+1 < len(args) {
				value = args[i+1]
				i++
			}

			switch letter {
			case 'I', 'i', 'J':
				replace = value
				if replace == "" {
					replace = findPath
				}
			case 'a':
				fromFile = true
			}
		}
	}

	return replace, fromFile
}

// xargsSeparateValue returns 1 when a long xargs option takes the next
// argument as its value, so that value is not read as an option.
func xargsSeparateValue(arg string, attached bool) int {
	if !attached && slices.Contains(launchers["xargs"].valueFlags, arg) {
		return 1
	}

	return 0
}

// xargsShortOption returns the option of a short cluster that takes a
// value, its attached value, and whether the value is the next argument.
func xargsShortOption(arg string) (letter byte, value string, next bool) {
	for j := 1; j < len(arg); j++ {
		switch {
		case strings.IndexByte(xargsShortValues, arg[j]) >= 0:
			return arg[j], arg[j+1:], j == len(arg)-1
		case strings.IndexByte(xargsShortOptional, arg[j]) >= 0:
			return arg[j], arg[j+1:], false
		}
	}

	return 0, "", false
}

// withUnknownInput fills an input xargs reads from stdin klaudiush cannot
// see into the command: each replace string becomes {}, which a program or
// subcommand word may not be.
func withUnknownInput(child Command, replace string) Command {
	child.Name = strings.ReplaceAll(child.Name, replace, findPath)
	child.Args = slices.Clone(child.Args)

	for i, arg := range child.Args {
		child.Args[i] = strings.ReplaceAll(arg, replace, findPath)
	}

	return child
}

// xargsCommands builds the commands xargs runs from literal stdin: one per
// input line with a replace string, otherwise one with the input appended.
func xargsCommands(child Command, stdin, replace string) []Command {
	if replace == "" {
		child.Args = append(slices.Clone(child.Args), strings.Fields(stdin)...)

		return []Command{child}
	}

	var cmds []Command

	for line := range strings.SplitSeq(strings.TrimSpace(stdin), "\n") {
		cmd := child
		cmd.Name = strings.ReplaceAll(child.Name, replace, line)
		cmd.Args = make([]string, len(child.Args))

		for i, arg := range child.Args {
			cmd.Args[i] = strings.ReplaceAll(arg, replace, line)
		}

		cmds = append(cmds, cmd)
	}

	return cmds
}

// shellLaunch returns what a shell runs: the command line after -c, a script
// file, or its stdin.
func shellLaunch(cmd Command) launch {
	operand, isScript, ok := shellOperand(cmd.Args)

	switch {
	case ok && isScript:
		return launch{scripts: []string{operand}}
	case ok:
		return launch{files: []scriptFile{{
			path: operand, explicit: true, args: argsAfter(cmd.Args, operand), withArgs: true,
		}}}
	case cmd.Stdin != "":
		return launch{scripts: []string{cmd.Stdin}}
	case cmd.StdinFile != "":
		return launch{files: []scriptFile{{path: cmd.StdinFile, explicit: true}}}
	default:
		return launch{}
	}
}

// shellOperand returns a shell's first operand: the command line it runs when
// a flag cluster carries -c, otherwise the script file it is given. -s makes
// the operands positional parameters, leaving stdin as the script.
func shellOperand(args []string) (operand string, isScript, ok bool) {
	sawC := false
	sawS := false

	for i := 0; i < len(args); i++ {
		arg := args[i]

		switch {
		case slices.Contains(shellValueFlags, arg):
			i++
		case arg == endOfOptions:
			if sawS && !sawC {
				return "", false, false
			}

			if i+1 < len(args) {
				return args[i+1], sawC, true
			}

			return "", false, false
		case strings.HasPrefix(arg, "--"), strings.HasPrefix(arg, "+"):
		case strings.HasPrefix(arg, "-"):
			cluster := arg[1:]
			if strings.Contains(cluster, "c") {
				sawC = true
			}

			sawS = sawS || strings.Contains(cluster, "s")
		default:
			if sawS && !sawC {
				return "", false, false
			}

			return arg, sawC, true
		}
	}

	return "", false, false
}

// interpreterLaunch returns the source a language interpreter runs: inline
// code, a script file, or stdin.
func interpreterLaunch(cmd Command, spec interpreter) launch {
	var l launch

	// An option klaudiush does not know may take a value, which then looks
	// like the script file, so later arguments are still read for code.
	operand := false
	stdinProgram := false

args:
	for i := 0; i < len(cmd.Args); i++ {
		arg := cmd.Args[i]

		switch {
		case slices.Contains(spec.stopFlags, arg):
			// python -m runs a module; what follows are its arguments.
			break args
		case slices.Contains(spec.fileFlags, arg) && i+1 < len(cmd.Args):
			l.files = append(l.files, scriptFile{path: cmd.Args[i+1], interpreter: true, explicit: true})
			i++
		case slices.Contains(spec.valueFlags, arg):
			i++
		case hasAttachedValue(arg, spec.valueFlags):
		case arg == "-" && spec.dashStdin && !operand && len(l.code) == 0:
			// python3 - "$f": the program comes from stdin and "$f" is its
			// argument, not a script file.
			stdinProgram = true

			break args
		case spec.codeFirst && !strings.HasPrefix(arg, "-") && len(l.code) == 0 && len(l.files) == 0:
			l.code = append(l.code, arg)

			break args
		case strings.HasPrefix(arg, "-"):
			value, attached, ok := spec.codeFlag(arg)

			switch {
			case ok && attached:
				l.code = append(l.code, value)
			case ok && i+1 < len(cmd.Args):
				l.code = append(l.code, cmd.Args[i+1])
				i++
			}
		case slices.Contains(spec.codeFlags, arg) && i+1 < len(cmd.Args):
			// A code "flag" without a dash, like deno's eval.
			l.code = append(l.code, cmd.Args[i+1])
			i++
		case !operand && len(l.code) == 0:
			// The first operand is the script, unless code came inline.
			l.files = append(l.files, scriptFile{path: arg, interpreter: !spec.shellLike, explicit: true})
			operand = true
		}
	}

	if len(l.code) == 0 && len(l.files) == 0 {
		l = stdinSource(cmd, spec)
		l.stdinProgram = stdinProgram
	}

	// A shell-like language runs its source as a command line too.
	if spec.shellLike {
		l.scripts = l.code
	}

	return l
}

// stdinSource returns what an interpreter given no code or script reads
// from stdin.
func stdinSource(cmd Command, spec interpreter) launch {
	switch {
	case cmd.Stdin != "":
		return launch{code: []string{cmd.Stdin}}
	case cmd.StdinFile != "":
		return launch{
			files: []scriptFile{
				{path: cmd.StdinFile, interpreter: !spec.shellLike, explicit: true},
			},
		}
	default:
		return launch{}
	}
}

// findExecCommands returns the commands find runs through -exec, -execdir,
// -ok and -okdir, each ending at ";" or "+".
func findExecCommands(cmd Command) []Command {
	var cmds []Command

	for i := 0; i < len(cmd.Args); i++ {
		switch cmd.Args[i] {
		case "-exec", "-execdir", "-ok", "-okdir":
		default:
			continue
		}

		end := i + 1
		for end < len(cmd.Args) && cmd.Args[end] != ";" && cmd.Args[end] != "+" {
			end++
		}

		if end > i+1 {
			cmds = append(cmds, childCommand(cmd, cmd.Args[i+1], cmd.Args[i+2:end]))
		}

		i = end
	}

	return cmds
}

// argRunners are the programs, besides launchers, shells and interpreters,
// that run a command named among their own arguments: remote and multiplexed
// shells, container and VM runners, tool and environment managers, sandboxes,
// secret injectors and command wrappers. A git or gh word among the arguments
// of any other program is data (zakwas propose add-permission deny 'git
// push'), however it is spelled, so the arguments of other programs are not
// scanned for a command line.
var argRunners = nameSet(`ssh mosh sshpass torsocks tmux screen byobu zellij parallel
	script expect gdb lldb sg newgrp runuser pkexec chroot nsenter unshare systemd-run
	xterm ansible pdsh pssh clush rlwrap ifne mise rtx asdf direnv devbox flox nix
	nix-shell nix-develop npm pnpm yarn bun uv poetry pdm rye hatch
	conda mamba micromamba pixi volta fnm kubectl oc gcloud limactl lima orb colima
	multipass vagrant lxc incus ctr wsl devcontainer act fakeroot bwrap firejail proot
	setpriv capsh sandbox-exec nsjail arch taskset numactl chrt cpulimit strace ltrace
	valgrind perf hyperfine op doppler aws-vault vault envchain dotenv dotenvx env-cmd
	sops chamber infisical teller gtimeout gnice gnohup gstdbuf genv gxargs gsudo bundle
	noglob nocorrect retry faketime taskpolicy lockf xcrun gum fd fdfind entr watchexec
	nodemon distrobox toolbox apptainer singularity minikube steam-run rtk ts repeat
	pueue foreman honcho nvm aqua devenv telepresence chpst envdir envconsul dtruss
	launchctl dagger pee
	bundler rbenv pyenv nodenv jenv goenv rvm chruby-exec ssh-agent gpg-agent
	dbus-run-session xvfb-run proxychains proxychains4 tsocks`)

// packageRunners run the package named by their first operand, handing it the
// rest as arguments (npx cowsay git push); only a tracked first operand
// (npx git push) or an option that names the command (npx -c 'git push')
// runs one of the words.
var packageRunners = nameSet("npx pnpx bunx uvx pipx")

// packageCommandOptions name the command a package runner runs, or the
// package that provides it.
var packageCommandOptions = nameSet("-c --call -p --package --from")

// packageRunnerRuns reports whether a package runner's arguments name a
// command to run.
func packageRunnerRuns(args []string) bool {
	for _, arg := range args {
		name, _, _ := strings.Cut(arg, "=")
		if packageCommandOptions[name] {
			return true
		}
	}

	operands := skipOptions(args)
	if len(operands) > 0 && operands[0] == "run" {
		operands = operands[1:]
	}

	return len(operands) > 0 && launchesTracked(operands[0], operands[1:])
}

// dataSubcommands are the subcommands of an argument runner whose operands
// belong to a task or script instead of naming a command to run: mise run
// test -- git push hands "git push" to the task.
var dataSubcommands = map[string]map[string]bool{
	"mise": nameSet("run r tasks"),
	"npm":  nameSet("run run-script test"),
	"pnpm": nameSet("run test"),
	"yarn": nameSet("run test"),
}

// runsArguments reports whether cmd may run a command named among its
// arguments, so scanLaunch has to look for one.
func runsArguments(cmd Command) bool {
	if packageRunners[cmd.Name] {
		return packageRunnerRuns(cmd.Args)
	}

	if !argRunners[cmd.Name] && !mayRunContainers(cmd.Name) && !cmd.unplacedProgram {
		return false
	}

	if skipped := dataSubcommands[cmd.Name]; skipped != nil {
		if rest := skipOptions(cmd.Args); len(rest) > 0 && skipped[rest[0]] {
			return false
		}
	}

	return true
}

// maxScannedRunners bounds the container runner names scanLaunch checks,
// each a pass over the rest of the arguments. Past it the next one is
// followed as a command, where the work budget applies.
const maxScannedRunners = 8

// scanLaunch finds a git, gh or shell invocation among the arguments of a
// command that is not a known launcher, covering runners such as mise exec,
// nix run, docker run and ssh without listing each one.
func scanLaunch(cmd Command) launch {
	if child, ok := remoteDynamicContainer(cmd); ok {
		return launch{commands: []Command{child}}
	}

	runners := 0

	for i, arg := range cmd.Args {
		rest := cmd.Args[i+1:]
		if len(rest) > 0 && rest[0] == endOfOptions {
			rest = rest[1:]
		}

		if isContainerRunner(commandName(arg)) {
			runners++
		}

		if runners > maxScannedRunners || launchesTracked(arg, rest) ||
			(i > 0 && runsScriptPath(cmd.Args[i-1], arg)) {
			child := childCommand(cmd, arg, rest)
			child.unplacedProgram = true

			return launch{commands: append(
				[]Command{child},
				afterDirectoryOperand(cmd, arg, rest)...,
			)}
		}

		// One argument holding a whole command line, as tmux, parallel and
		// script -c take it.
		if fields := strings.Fields(
			arg,
		); len(fields) > 1 &&
			launchesTracked(fields[0], fields[1:]) {
			return launch{scripts: []string{arg}}
		}
	}

	return launch{}
}

// remoteDynamicContainer reports a container subcommand built dynamically
// after a remote launcher has reached its command operand.
func remoteDynamicContainer(cmd Command) (Command, bool) {
	for at, arg := range cmd.Args {
		if !remoteCommandAt(cmd, at) {
			continue
		}

		name := arg
		rest := cmd.Args[at+1:]

		if fields := remoteShellFields(arg); len(fields) > 1 {
			name = fields[0]
			rest = slices.Concat(fields[1:], rest)
		}

		if !isContainerRunner(commandName(name)) {
			continue
		}

		_, detail := runSubcommand(rest, mayBeDynamic)
		if detail != "" {
			return childCommand(cmd, name, rest), true
		}
	}

	return Command{}, false
}

var remoteParam = regexp.MustCompile(`^"?\$([A-Za-z_][A-Za-z0-9_]*|[0-9@*#?!$-])`)

// remoteShellFields marks expansions interpreted by the remote shell.
func remoteShellFields(command string) []string {
	fields := strings.Fields(command)

	for i, field := range fields {
		match := remoteParam.FindStringSubmatch(field)
		switch {
		case len(match) > 1:
			fields[i] = "${" + match[1] + "}"
		case strings.HasPrefix(field, "$("), strings.HasPrefix(field, "`"):
			fields[i] = unresolvedWord
		}
	}

	return fields
}

func remoteCommandAt(cmd Command, at int) bool {
	switch cmd.Name {
	case "ssh":
		idx, ok := commandIndex(launcher{
			valueFlags: strings.Fields(
				"-B -b -c -D -E -e -F -I -i -J -L -l -m -O -o -P -p -Q -R -S -W -w",
			),
			stopFlags:   strings.Fields("-G -N -O -Q -V"),
			shortValues: "BbcDEeFIiJLlmOopQRSWw",
			operands:    1,
		}, cmd.Args)

		return ok && idx == at
	case "mosh":
		idx, ok := commandIndex(launcher{
			valueFlags:  strings.Fields("-p --bind-server --family --predict --ssh"),
			stopFlags:   strings.Fields("--help --version"),
			shortValues: "p",
			operands:    1,
		}, cmd.Args)

		return ok && idx == at
	case "kubectl", "oc":
		return kubectlRemoteCommandAt(cmd.Args, at)
	case "gcloud":
		return gcloudRemoteCommandAt(cmd.Args, at)
	default:
		return false
	}
}

func kubectlRemoteCommandAt(args []string, at int) bool {
	idx, ok := commandIndex(launcher{valueFlags: strings.Fields(
		"-n -s --namespace --context --cluster --user --kubeconfig --server --token " +
			"--request-timeout --cache-dir --as --as-group --as-uid " +
			"--certificate-authority --client-certificate --client-key --password " +
			"--profile --profile-output --tls-server-name --username",
	)}, args)
	if !ok || args[idx] != execBuiltin {
		return false
	}

	return separatedRemoteCommandAt(args, idx, at)
}

func gcloudRemoteCommandAt(args []string, at int) bool {
	compute, ok := commandIndex(launcher{valueFlags: gcloudValueFlags()}, args)
	if !ok || args[compute] != "compute" {
		return false
	}

	sshOffset, ok := commandIndex(launcher{valueFlags: append(
		gcloudValueFlags(), "--zone",
	)}, args[compute+1:])
	if !ok {
		return false
	}

	ssh := compute + 1 + sshOffset
	if args[ssh] != "ssh" {
		return false
	}

	return separatedRemoteCommandAt(args, ssh, at)
}

func gcloudValueFlags() []string {
	return strings.Fields(
		"--account --access-token-file --billing-project --configuration --flags-file " +
			"--flatten --format --impersonate-service-account --project --trace-token --verbosity",
	)
}

func separatedRemoteCommandAt(args []string, launcherAt, commandAt int) bool {
	for i := launcherAt + 1; i < commandAt; i++ {
		if args[i] == endOfOptions {
			return i > launcherAt+1 && i+1 == commandAt
		}
	}

	return false
}

// launchesTracked reports whether arg followed by rest runs something worth
// following: a validated git or gh command, a shell given a script, an
// interpreter, a launcher, eval or source, a shell script given by path, or a
// container run with --entrypoint or exec.
func launchesTracked(arg string, rest []string) bool {
	name := commandName(arg)
	_, isInterpreter := interpreters[name]
	_, isLauncher := launchers[name]

	switch {
	case name == gitProgram || name == hubCLI:
		idx := gitSubcommandIndex(rest)

		return idx >= 0 &&
			(validatedGitSubcommands[rest[idx]] || commandWordDetail(rest[idx]) != "")
	case strings.HasPrefix(name, "git-"):
		sub := strings.TrimPrefix(name, "git-")

		return validatedGitSubcommands[sub] || commandWordDetail(sub) != ""
	case name == ghCLI:
		return len(rest) > 0 && (validatedGHCommands[rest[0]] || commandWordDetail(rest[0]) != "")
	case shells[name]:
		_, _, ok := shellOperand(rest)

		return ok
	case isContainerRunner(name):
		return containerRuns(rest).tracked() || mayHideEntrypoint(rest) ||
			containerExecSubcommand(rest) >= 0 || runsDynamicWords(rest)
	default:
		return isInterpreter || isLauncher || name == evalBuiltin || name == sourceBuiltin
	}
}

// runsDynamicWords reports a literal run or create subcommand followed by a
// word that is not literal, which only the walker can read. A dynamic word
// next to a runner name among another program's arguments is far more often
// data (systemctl restart docker "$X").
func runsDynamicWords(rest []string) bool {
	at, _ := runSubcommand(rest, mayBeDynamic)

	return at >= 0 && slices.ContainsFunc(rest[at:], mayBeDynamic)
}

// runsScriptPath reports whether arg is a shell script path that an unknown
// runner executes, as in "pnpm exec ./x.sh". A linter or editor given the
// same path only reads it, so the path counts only after an exec marker.
func runsScriptPath(prev, arg string) bool {
	return execMarkers[prev] && strings.Contains(arg, "/") && shellScriptExtensions[path.Ext(arg)]
}

// afterDirectoryOperand returns the command a runner's exec subcommand runs
// after its directory operand: direnv exec . git push takes "." (or ./, or
// any path) as a directory, not as the program exec runs. Only the word
// after the directory is the program, so direnv exec . echo git runs echo.
func afterDirectoryOperand(cmd Command, arg string, rest []string) []Command {
	if !dirOperandRunners[cmd.Name] || arg != "exec" || len(rest) < 2 ||
		strings.HasPrefix(rest[0], "-") {
		return nil
	}

	return []Command{childCommand(cmd, rest[1], rest[2:])}
}

// dirOperandRunners take a directory before the command their exec
// subcommand runs.
var dirOperandRunners = nameSet("direnv")

var (
	// execMarkers precede the command a runner executes.
	execMarkers = nameSet("-- exec run x")
	// shellScriptExtensions mark files a runner executes as shell scripts.
	shellScriptExtensions = nameSet(".sh .bash .zsh")
)

// gitSubcommandIndex returns the position of git's subcommand, after any
// global options, or -1 when there is none.
func gitSubcommandIndex(args []string) int {
	idx := parseGlobalOptions(args, &GitCommand{GlobalOptions: make(map[string]string)})
	if idx >= len(args) {
		return -1
	}

	return idx
}

// childCommand builds a command launched by parent, keeping its context.
func childCommand(parent Command, name string, args []string) Command {
	return Command{
		Name:             name,
		Args:             args,
		Location:         parent.Location,
		Type:             parent.Type,
		WorkingDirectory: parent.WorkingDirectory,
		DirUnknown:       parent.DirUnknown,
		DirComputed:      parent.DirComputed,
		Dynamic:          parent.Dynamic,
		Stdin:            parent.Stdin,
		StdinFile:        parent.StdinFile,
		startup:          parent.startup,
		dynamicWords:     parent.dynamicWords,
		written:          parent.written,
		argTexts:         parent.argTexts,
		stdinText:        parent.stdinText,
		heredoc:          parent.heredoc,
		quoting:          parent.quoting,
		isolated:         parent.isolated,
		unplacedProgram:  parent.unplacedProgram,
	}
}
