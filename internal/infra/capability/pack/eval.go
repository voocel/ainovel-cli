package pack

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/voocel/ainovel-cli/internal/domain/model"
	"github.com/voocel/ainovel-cli/internal/infra/jsonc"
)

type EvalCheckType string

const (
	EvalContains    EvalCheckType = "contains"
	EvalNotContains EvalCheckType = "not_contains"
	EvalMinRunes    EvalCheckType = "min_runes"
	EvalMatches     EvalCheckType = "matches"
)

type EvalCheck struct {
	ID      string        `json:"id"`
	Type    EvalCheckType `json:"type"`
	Text    string        `json:"text,omitempty"`
	Min     int           `json:"min,omitempty"`
	pattern *regexp.Regexp
}

type EvalSuite struct {
	ID     string      `json:"id"`
	Checks []EvalCheck `json:"checks"`
	source string
}

type EvalCheckResult struct {
	ID     string        `json:"id"`
	Type   EvalCheckType `json:"type"`
	Passed bool          `json:"passed"`
}

type EvalSuiteResult struct {
	ID     string            `json:"id"`
	Source string            `json:"source"`
	Passed bool              `json:"passed"`
	Checks []EvalCheckResult `json:"checks"`
}

type EvalResult struct {
	Evaluated bool              `json:"evaluated"`
	Passed    bool              `json:"passed"`
	Suites    []EvalSuiteResult `json:"suites"`
}

type EvalPlan []EvalSuite

func ParseEvals(manifest model.PackManifest) (EvalPlan, error) {
	paths := slices.Sorted(maps.Keys(manifest.EvalData))
	suites := make(EvalPlan, 0, len(paths))
	seenIDs := make(map[string]struct{}, len(paths))
	for _, path := range paths {
		var suite EvalSuite
		if err := jsonc.Decode([]byte(manifest.EvalData[path]), &suite); err != nil {
			return nil, fmt.Errorf("decode pack eval %q: %w", path, err)
		}
		if err := suite.validate(); err != nil {
			return nil, fmt.Errorf("pack eval %q: %w", path, err)
		}
		if _, exists := seenIDs[suite.ID]; exists {
			return nil, fmt.Errorf("duplicate pack eval id %q: %w", suite.ID, model.ErrInvalid)
		}
		seenIDs[suite.ID] = struct{}{}
		suite.source = path
		suites = append(suites, suite)
	}
	return suites, nil
}

func RunEvals(manifest model.PackManifest, output string) (EvalResult, error) {
	output, err := model.NormalizePackText(output)
	if err != nil {
		return EvalResult{}, err
	}
	suites, err := ParseEvals(manifest)
	if err != nil {
		return EvalResult{}, err
	}
	return suites.Evaluate(output), nil
}

// Evaluate 对已统一换行的正文复用编译好的检查项。
func (suites EvalPlan) Evaluate(output string) EvalResult {
	result := EvalResult{Evaluated: len(suites) > 0, Passed: len(suites) > 0, Suites: make([]EvalSuiteResult, 0, len(suites))}
	for _, suite := range suites {
		suiteResult := EvalSuiteResult{ID: suite.ID, Source: suite.source, Passed: true, Checks: make([]EvalCheckResult, 0, len(suite.Checks))}
		for _, check := range suite.Checks {
			passed := false
			switch check.Type {
			case EvalContains:
				passed = strings.Contains(output, check.Text)
			case EvalNotContains:
				passed = !strings.Contains(output, check.Text)
			case EvalMinRunes:
				passed = utf8.RuneCountInString(output) >= check.Min
			case EvalMatches:
				passed = check.pattern.MatchString(output)
			}
			suiteResult.Checks = append(suiteResult.Checks, EvalCheckResult{ID: check.ID, Type: check.Type, Passed: passed})
			suiteResult.Passed = suiteResult.Passed && passed
		}
		result.Suites = append(result.Suites, suiteResult)
		result.Passed = result.Passed && suiteResult.Passed
	}
	return result
}

func (suite EvalSuite) validate() error {
	if strings.TrimSpace(suite.ID) == "" || len(suite.Checks) == 0 {
		return fmt.Errorf("eval id and checks are required: %w", model.ErrInvalid)
	}
	seen := make(map[string]struct{}, len(suite.Checks))
	for index, check := range suite.Checks {
		if strings.TrimSpace(check.ID) == "" {
			return fmt.Errorf("eval check %d requires an id: %w", index, model.ErrInvalid)
		}
		if _, exists := seen[check.ID]; exists {
			return fmt.Errorf("duplicate eval check %q: %w", check.ID, model.ErrInvalid)
		}
		seen[check.ID] = struct{}{}
		switch check.Type {
		case EvalContains, EvalNotContains, EvalMatches:
			if check.Text == "" || check.Min != 0 {
				return fmt.Errorf("eval check %q requires text and forbids min: %w", check.ID, model.ErrInvalid)
			}
			if check.Type == EvalMatches {
				pattern, err := regexp.Compile(check.Text)
				if err != nil {
					return fmt.Errorf("检查项 %q 正则无效: %v: %w", check.ID, err, model.ErrInvalid)
				}
				suite.Checks[index].pattern = pattern
			}
		case EvalMinRunes:
			if check.Min <= 0 || check.Text != "" {
				return fmt.Errorf("eval check %q requires a positive min and forbids text: %w", check.ID, model.ErrInvalid)
			}
		default:
			return fmt.Errorf("eval check %q has unknown type %q: %w", check.ID, check.Type, model.ErrInvalid)
		}
	}
	return nil
}
