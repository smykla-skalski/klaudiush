package suggest

import (
	"regexp"

	"github.com/cockroachdb/errors"

	"github.com/smykla-skalski/klaudiush/internal/templates"
)

// headingRegex finds a heading with no empty line after it, which the
// markdown validator rejects.
var headingRegex = regexp.MustCompile(`(?m)^(##+ .*)\n([^\n])`)

// Render executes the KLAUDIUSH.md template with the given data.
func Render(data *SuggestData) (string, error) {
	result, err := templates.Execute(klaudiushMDTemplate, data)
	if err != nil {
		return "", errors.Wrap(err, "rendering KLAUDIUSH.md template")
	}

	return headingRegex.ReplaceAllString(result, "$1\n\n$2"), nil
}
