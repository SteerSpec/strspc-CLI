package cmd

import (
	"fmt"

	"github.com/SteerSpec/strspc-manager/src/entity"
)

// checkAppliesToChange refuses a note change that touches an applies_to note
// of the rule ruleID in f: adding one (old nil, newType applies_to),
// changing one, or retyping a note to or from that type. The rule must be
// Draft, as its applies_to note is fixed once it leaves Draft (NTE-048,
// RD036), and it may hold no other applies_to note (NTE-047, RL052). A change
// that touches no applies_to note, or names a rule f doesn't hold, is left to
// entityops.
func checkAppliesToChange(f *entity.File, ruleID string, old *entity.Note, newType string) error {
	touches := newType == entity.NoteTypeAppliesTo || (old != nil && old.Type == entity.NoteTypeAppliesTo)
	if !touches {
		return nil
	}
	var rule *entity.Rule
	for i := range f.Rules {
		if f.Rules[i].ID == ruleID {
			rule = &f.Rules[i]
		}
	}
	if rule == nil {
		return nil
	}
	if rule.State != entity.StateDraft {
		what := "add an applies_to note to"
		if old != nil {
			what = "change the applies_to note of"
			if old.Type != entity.NoteTypeAppliesTo {
				what = "retype a note to applies_to on"
			}
		}
		return fmt.Errorf("can't %s rule %s: its applies_to note is fixed once the rule leaves Draft, and it is in state %s (RD036)",
			what, printableText(ruleID), printableText(rule.State))
	}
	if newType != entity.NoteTypeAppliesTo {
		return nil
	}
	for _, n := range f.Notes {
		if n.RuleRef == ruleID && n.Type == entity.NoteTypeAppliesTo && (old == nil || n.ID != old.ID) {
			return fmt.Errorf("rule %s already has applies_to note %s, and a rule holds at most one (RL052): change it with strspc note update %s",
				printableText(ruleID), printableText(n.ID), printableText(n.ID))
		}
	}
	return nil
}
