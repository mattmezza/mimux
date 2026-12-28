// SPDX-License-Identifier: AGPL-3.0-only
package filter

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// stubRuleStore is a minimal RuleStore for exercising the HTTP handlers
// without a real database.
type stubRuleStore struct {
	rules   []Rule
	recent  []MessageMeta
	created *Rule
}

func (s *stubRuleStore) ListRules() ([]Rule, error) { return s.rules, nil }
func (s *stubRuleStore) GetRule(id int64) (*Rule, error) {
	for i := range s.rules {
		if s.rules[i].ID == id {
			return &s.rules[i], nil
		}
	}
	return nil, nil
}
func (s *stubRuleStore) CreateRule(r *Rule) error       { s.created = r; return nil }
func (s *stubRuleStore) UpdateRule(r Rule) error        { return nil }
func (s *stubRuleStore) DeleteRule(id int64) error      { return nil }
func (s *stubRuleStore) ToggleRule(id int64) error      { return nil }
func (s *stubRuleStore) ReorderRules(ids []int64) error { return nil }
func (s *stubRuleStore) RecentInbox(account string, limit int) ([]MessageMeta, error) {
	return s.recent, nil
}

var testRule = Rule{
	ID: 1, Name: "Newsletters", Enabled: true,
	Conditions: []Condition{{Field: FieldFrom, Op: OpContains, Value: "newsletter"}},
	Actions:    []Action{{Type: ActionMove, Arg: "Archive"}},
}

func TestListProvidesRuleSummary(t *testing.T) {
	rs := &stubRuleStore{rules: []Rule{testRule}}
	r := Routes(rs, false, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != 200 {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	var result struct{ Rules []ruleView }
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Rules) != 1 {
		t.Fatalf("rules = %+v", result.Rules)
	}
	rule := result.Rules[0]
	if rule.ID != testRule.ID || len(rule.ConditionLabels) != 1 || rule.ConditionLabels[0] != `From contains "newsletter"` ||
		len(rule.ActionLabels) != 1 || rule.ActionLabels[0] != "Move to Archive" {
		t.Fatalf("unexpected rule summary: %+v", rule)
	}
}

// TestDryRunListsMatches: "test against recent mail" runs the same conditions
// the sync loop runs, over stored mail, and lists what would have matched. A
// read and nothing else — the non-matching message must not appear either.
func TestDryRunListsMatches(t *testing.T) {
	rs := &stubRuleStore{
		rules: []Rule{testRule},
		recent: []MessageMeta{
			{From: "newsletter@example.com", Subject: "This week's picks"},
			{From: "alice@example.com", Subject: "Lunch?"},
		},
	}
	r := Routes(rs, false, nil)

	req := httptest.NewRequest("GET", "/?edit=1&test=1", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	body := w.Body.String()
	if !strings.Contains(body, "This week's picks") {
		t.Errorf("dry run did not list the matching message; got:\n%s", body)
	}
	if strings.Contains(body, "Lunch?") {
		t.Error("dry run listed a message the rule does not match")
	}
}

// TestArgLessActionDropsItsArgument: the form keeps one arg input per action
// row and only hides it, so switching "move to Archive" to "star" still posts
// the stale value. Storing it would render the rule as `Star Archive`.
func TestArgLessActionDropsItsArgument(t *testing.T) {
	rs := &stubRuleStore{}
	r := Routes(rs, false, nil)

	form := url.Values{
		"name":       {"Star it"},
		"cond_field": {"from"}, "cond_op": {"contains"}, "cond_value": {"alice"},
		"act_type": {"star"}, "act_arg": {"Archive"},
	}
	req := httptest.NewRequest("POST", "/", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != 303 {
		t.Fatalf("status = %d, want 303; body: %s", w.Code, w.Body.String())
	}
	if rs.created == nil {
		t.Fatal("no rule was created")
	}
	if arg := rs.created.Actions[0].Arg; arg != "" {
		t.Errorf("stored action arg = %q, want it dropped", arg)
	}
}
