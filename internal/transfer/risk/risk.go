// Package risk decides whether a transfer may go ahead: allow it, ask a
// person to review it, or deny it. Every decision comes with its reason.
package risk

import "time"

type Decision int

const (
	Allow Decision = iota
	Review
	Deny
)

func (d Decision) String() string {
	return [...]string{"allow", "review", "deny"}[d]
}

type Signals struct {
	Amount         int64
	Recent         Recent
	RecentUnknown  bool
	ReceiverFrozen bool
	ReceiverAge    time.Duration
	PaidBefore     bool
}

type Rule interface {
	Evaluate(s Signals) (Decision, string)
}

type Check struct {
	Name     string
	Decision Decision
	Match    func(s Signals) bool
}

func (c Check) Evaluate(s Signals) (Decision, string) {
	if c.Match(s) {
		return c.Decision, c.Name
	}
	return Allow, ""
}

type Assesment struct {
	Decision Decision
	Reasons  []string
}

type Engine struct {
	rules []Rule
}

func NewEngine(rules ...Rule) *Engine {
	return &Engine{rules: rules}
}

func (e *Engine) Evaluate(s Signals) (a Assesment) {
	for _, r := range e.rules {
		if d, reason := r.Evaluate(s); d != Allow {
			a.Decision = max(a.Decision, d)
			a.Reasons = append(a.Reasons, reason)
		}
	}
	return
}
