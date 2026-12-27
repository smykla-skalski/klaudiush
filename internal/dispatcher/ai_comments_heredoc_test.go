package dispatcher_test

import (
	"context"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/smykla-skalski/klaudiush/internal/dispatcher"
	"github.com/smykla-skalski/klaudiush/internal/validator"
	"github.com/smykla-skalski/klaudiush/internal/validators/file"
	"github.com/smykla-skalski/klaudiush/pkg/config"
	"github.com/smykla-skalski/klaudiush/pkg/hook"
	"github.com/smykla-skalski/klaudiush/pkg/logger"
)

var _ = Describe("Dispatcher Bash heredoc writes", func() {
	var repo string

	BeforeEach(func() {
		dir, err := filepath.EvalSymlinks(GinkgoT().TempDir())
		Expect(err).NotTo(HaveOccurred())

		repo = dir
		Expect(os.MkdirAll(filepath.Join(repo, "src"), 0o700)).To(Succeed())
		Expect(os.WriteFile(
			filepath.Join(repo, "src", "lib.rs"),
			[]byte("pub fn one() -> u8 {\n    1\n}\n"),
			0o600,
		)).To(Succeed())
	})

	dispatchCommand := func(command string) []*dispatcher.ValidationError {
		reg := validator.NewRegistry()
		reg.Register(
			file.NewAICommentValidator(
				logger.NewNoOpLogger(),
				&config.AICommentValidatorConfig{Mode: config.AICommentModeStrict},
				nil,
			),
			validator.ToolTypeIs(hook.ToolTypeWrite),
		)

		return dispatcher.NewDispatcher(reg, logger.NewNoOpLogger()).Dispatch(
			context.Background(),
			&hook.Context{
				Provider:   hook.ProviderClaude,
				Event:      hook.CanonicalEventBeforeTool,
				EventType:  hook.EventTypePreToolUse,
				ToolName:   hook.ToolTypeBash,
				ToolFamily: hook.ToolFamilyShell,
				WorkingDir: repo,
				ToolInput: hook.ToolInput{
					Command: command,
				},
			},
		)
	}

	DescribeTable(
		"checks tee heredocs at each real destination",
		func(cmd, body string, count int) {
			errs := dispatchCommand(cmd + "\n" + body + "\nEOF")
			Expect(errs).To(HaveLen(count))

			for _, err := range errs {
				Expect(err.Validator).To(Equal("validate-ai-comments"))
			}
		},
		Entry(
			"profile",
			"tee iso.sb <<'EOF' >/dev/null",
			`(deny file-read-data (regex #"secrets\.yaml$") (regex #"\.env$") (subpath "/private/var/run"))`,
			0,
		),
		Entry("real comment", "tee iso.sb <<'EOF' >/dev/null", "(allow default) ; Set policy", 1),
		Entry("plain tee", "tee iso.sb <<'EOF'", "; Set policy", 1),
		Entry("overridden input", "tee iso.sb <<'EOF' </dev/null", "; Set policy", 0),
		Entry("other descriptor", "tee iso.sb 3<<'EOF'", "; Set policy", 0),
		Entry("launcher", "env tee iso.sb <<'EOF'", "; Set policy", 1),
		Entry(
			"append to multiple profiles",
			"tee -a a.sb b.sb <<'EOF' >/dev/null",
			"; Set policy",
			2,
		),
		Entry("real stdout", "tee iso.sb <<'EOF' >copy.py", "# Set policy", 1),
		Entry(
			"other command in same invocation",
			"tee iso.sb <<'EOF' >/dev/null\n(allow default)\nEOF\ncat >copy.py <<'EOF'",
			"# Set policy",
			1,
		),
	)

	dispatch := func(appended string) []*dispatcher.ValidationError {
		return dispatchCommand("cat >> src/lib.rs <<'EOF'\n" + appended + "EOF")
	}

	It("allows a test module with attributes", func() {
		Expect(dispatch(
			"#[cfg(test)]\nmod tests {\n    #[test]\n    fn one_is_one() {\n        assert_eq!(super::one(), 1);\n    }\n}\n",
		)).To(BeEmpty())
	})

	It("blocks a comment in the appended text", func() {
		errs := dispatch("#[must_use]\npub fn two() -> u8 {\n    2 // holds the second value\n}\n")
		Expect(errs).To(HaveLen(1))
		Expect(errs[0].Validator).To(Equal("validate-ai-comments"))
		Expect(errs[0].Message).To(HaveSuffix("\n\nLine 3: // holds the second value"))
	})
})
