package dispatcher_test

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/smykla-skalski/klaudiush/internal/dispatcher"
	"github.com/smykla-skalski/klaudiush/internal/validator"
	"github.com/smykla-skalski/klaudiush/pkg/config"
	"github.com/smykla-skalski/klaudiush/pkg/hook"
	"github.com/smykla-skalski/klaudiush/pkg/logger"
)

// warningValidator reports the combined findings without blocking.
type warningValidator struct{ combinedValidator }

func (v warningValidator) Validate(ctx context.Context, hookCtx *hook.Context) *validator.Result {
	result := v.combinedValidator.Validate(ctx, hookCtx)
	result.ShouldBlock = false

	return result
}

// codelessValidator adds a finding without a code of its own.
type codelessValidator struct{ combinedValidator }

func (v codelessValidator) Validate(ctx context.Context, hookCtx *hook.Context) *validator.Result {
	return v.combinedValidator.Validate(ctx, hookCtx).
		AddFinding(validator.Finding{Message: "no code"})
}

var _ = Describe("overrides", func() {
	dispatch := func(v validator.Validator, disabled ...string) []*dispatcher.ValidationError {
		entries := make(map[string]*config.OverrideEntry, len(disabled))
		for _, key := range disabled {
			entries[key] = &config.OverrideEntry{}
		}

		reg := validator.NewRegistry()
		reg.Register(v, validator.EventTypeIs(hook.EventTypePreToolUse))

		log := logger.NewNoOpLogger()
		disp := dispatcher.NewDispatcherWithOptions(
			reg, log, dispatcher.NewSequentialExecutor(log),
			dispatcher.WithOverrides(&config.OverridesConfig{Entries: entries}),
		)

		return disp.Dispatch(context.Background(), &hook.Context{
			EventType: hook.EventTypePreToolUse,
			Event:     hook.CanonicalEventBeforeTool,
			ToolName:  hook.ToolTypeBash,
		})
	}

	It("keeps enabled findings when the primary code is disabled", func() {
		errs := dispatch(combinedValidator{}, "GIT004")

		Expect(errs).To(HaveLen(1))
		Expect(errs[0].ShouldBlock).To(BeTrue())
		Expect(errs[0].Reference).To(Equal(validator.RefGitBadBody))
		Expect(errs[0].Findings).To(HaveLen(2))
	})

	It("drops only the findings of a disabled secondary code", func() {
		errs := dispatch(combinedValidator{}, "GIT005")

		Expect(errs).To(HaveLen(1))
		Expect(errs[0].Reference).To(Equal(validator.RefGitBadTitle))
		Expect(errs[0].Message).To(Equal("Title too long"))
		Expect(errs[0].Findings).To(HaveLen(2))
		Expect(errs[0].Findings[1].Reference).To(Equal(validator.RefGitPRRef))
	})

	It("drops the error when every code is disabled", func() {
		Expect(dispatch(combinedValidator{}, "GIT004", "GIT005", "GIT011")).To(BeEmpty())
		Expect(dispatch(combinedValidator{}, "git.commit")).To(BeEmpty())
	})

	It("leaves the error whole when no reported code is disabled", func() {
		errs := dispatch(combinedValidator{}, "GIT010")

		Expect(errs).To(HaveLen(1))
		Expect(errs[0].Findings).To(HaveLen(3))
	})

	It("treats a finding without a code as part of the primary code", func() {
		errs := dispatch(codelessValidator{}, "GIT004")

		Expect(errs).To(HaveLen(1))
		Expect(errs[0].Findings).To(HaveLen(2))

		errs = dispatch(codelessValidator{}, "GIT005")

		Expect(errs).To(HaveLen(1))
		Expect(errs[0].Findings).To(HaveLen(3))
	})

	It("does not turn a warning into a block", func() {
		errs := dispatch(warningValidator{}, "GIT004")

		Expect(errs).To(HaveLen(1))
		Expect(errs[0].Reference).To(Equal(validator.RefGitBadBody))
		Expect(errs[0].ShouldBlock).To(BeFalse())
	})
})
