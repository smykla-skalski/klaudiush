package suggest_test

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/smykla-skalski/klaudiush/internal/suggest"
	"github.com/smykla-skalski/klaudiush/pkg/config"
)

var _ = Describe("Sync failures", func() {
	var (
		root, state string
		gen         *suggest.Generator
	)

	rules := func() string { return filepath.Join(root, suggest.DefaultFileName) }

	refresh := func(load func() (*config.Config, error)) (bool, error) {
		return suggest.Refresh(root, "test", load)
	}

	changed := func() (*config.Config, error) {
		return &config.Config{Rules: &config.RulesConfig{
			Rules: []config.RuleConfig{{Name: "new"}},
		}}, nil
	}

	create := func() {
		Expect(gen.Apply(rules())).To(Succeed())
		Expect(suggest.Register(rules())).To(Succeed())
	}

	record := func(content string) {
		dir := filepath.Join(state, "klaudiush")
		Expect(os.MkdirAll(dir, 0o700)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(dir, "rules_files.json"), []byte(content), 0o600)).
			To(Succeed())
	}

	BeforeEach(func() {
		root = GinkgoT().TempDir()
		state = GinkgoT().TempDir()
		GinkgoT().Setenv("XDG_STATE_HOME", state)

		gen = suggest.NewGenerator(&config.Config{}, "test")
	})

	It("treats an empty record as nothing recorded", func() {
		Expect(gen.Apply(rules())).To(Succeed())
		record("")

		Expect(refresh(changed)).To(BeFalse())
	})

	It("reports a corrupt record", func() {
		create()
		record("not json")

		_, err := refresh(changed)
		Expect(err).To(MatchError(ContainSubstring("parsing the rules file record")))
		Expect(suggest.Register(rules())).NotTo(Succeed())
	})

	It("reports a state directory it cannot create", func() {
		Expect(gen.Apply(rules())).To(Succeed())
		Expect(os.WriteFile(filepath.Join(state, "klaudiush"), nil, 0o600)).To(Succeed())

		Expect(suggest.Register(rules())).NotTo(Succeed())
	})

	It("refuses to record a missing or unmarked file", func() {
		Expect(suggest.Register(rules())).NotTo(Succeed())
		Expect(os.WriteFile(rules(), []byte("mine\n"), 0o600)).To(Succeed())
		Expect(suggest.Register(rules())).To(MatchError(ContainSubstring("no klaudiush hash")))
	})

	It("reports a configuration it cannot load", func() {
		create()

		_, err := refresh(func() (*config.Config, error) { return nil, os.ErrPermission })
		Expect(err).To(MatchError(ContainSubstring("loading configuration")))
	})

	It("leaves a rules path that is not a regular file", func() {
		Expect(os.Mkdir(rules(), 0o700)).To(Succeed())

		_, err := refresh(changed)
		Expect(err).To(MatchError(ContainSubstring("not a regular file")))
		Expect(gen.Apply(rules())).NotTo(Succeed())
	})

	It("does not replace a broken symlink", func() {
		Expect(os.Symlink("missing.md", rules())).To(Succeed())

		Expect(gen.Apply(rules())).To(MatchError(ContainSubstring("broken symlink")))
	})

	It("reports instruction files it cannot include from", func() {
		Expect(os.Mkdir(filepath.Join(root, "CLAUDE.md"), 0o700)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(root, "GEMINI.md"), nil, 0o400)).To(Succeed())

		changedFiles, err := gen.Include(root)
		Expect(changedFiles).To(Equal([]string{"AGENTS.md"}))
		Expect(err).To(MatchError(And(
			ContainSubstring("CLAUDE.md"),
			ContainSubstring("read-only"),
		)))
	})

	It("lists nothing for disabled validators", func() {
		off := false
		disabled := config.ValidatorConfig{Enabled: &off}
		data := suggest.Collect(&config.Config{
			Validators: &config.ValidatorsConfig{
				Git: &config.GitConfig{
					Push:   &config.PushValidatorConfig{ValidatorConfig: disabled},
					Branch: &config.BranchValidatorConfig{ValidatorConfig: disabled},
					PR:     &config.PRValidatorConfig{ValidatorConfig: disabled},
				},
				Secrets: &config.SecretsConfig{
					Secrets: &config.SecretsValidatorConfig{ValidatorConfig: disabled},
				},
			},
			Rules: &config.RulesConfig{Enabled: &off},
		}, "test")

		Expect(data.Push).To(BeNil())
		Expect(data.Branch).To(BeNil())
		Expect(data.PR).To(BeNil())
		Expect(data.Secrets).To(BeNil())
		Expect(data.Rules).To(BeEmpty())
	})
})
