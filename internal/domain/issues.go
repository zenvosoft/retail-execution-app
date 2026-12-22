package domain

import (
	"fmt"
	"sort"
	"time"

	"zenvosoft.com/retail-execution-app/internal/platform/audit"
	"zenvosoft.com/retail-execution-app/internal/platform/fault"
	"zenvosoft.com/retail-execution-app/internal/platform/store"
)

// raise opens an issue, or counts it again when it is known. A problem that was
// reported as fixed but is still there is opened again.
func (s *Service) raise(tx *store.Tx, actor string, v Visit, kind string, ref int64, text string, rules Settings) error {
	due := Today().AddDate(0, 0, int(rules.DueDays))
	i, known := s.issues.First(tx, func(i Issue) bool { return i.StoreID == v.StoreID && i.Kind == kind && i.RefID == ref && i.Live() })
	if !known {
		i = Issue{StoreID: v.StoreID, VisitID: v.ID, LastID: v.ID, Kind: kind, RefID: ref, Text: text, Owner: actor, Due: due, Status: IssueOpen, Seen: 1}
		if err := s.issues.Insert(tx, &i); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "found", "issue", i.ID, text)
	}
	action := "seen again"
	if i.Status == IssueFixed {
		action, i.Status, i.Due = "opened again", IssueOpen, due
	}
	i.Seen, i.LastID, i.Text = i.Seen+1, v.ID, text
	if err := s.issues.Update(tx, &i); err != nil {
		return err
	}
	return s.audit.Add(tx, actor, action, "issue", i.ID, text)
}

// confirm closes the live issue about something that is fine now.
func (s *Service) confirm(tx *store.Tx, actor string, v Visit, kind string, ref int64) (int, error) {
	i, known := s.issues.First(tx, func(i Issue) bool { return i.StoreID == v.StoreID && i.Kind == kind && i.RefID == ref && i.Live() })
	if !known {
		return 0, nil
	}
	i.Status, i.EndedAt, i.EndedBy, i.EndVisit = IssueSolved, time.Now().UTC(), actor, v.ID
	if err := s.issues.Update(tx, &i); err != nil {
		return 0, err
	}
	return 1, s.audit.Add(tx, actor, "solved", "issue", i.ID, "seen in "+v.Number())
}

// IssueRow is an issue with its store.
type IssueRow struct {
	Issue
	Store Store
}

// issueRows lists issues: live ones by due day, then the ended ones, latest first.
func (s *Service) issueRows(tx *store.Tx, keep func(Issue) bool) ([]IssueRow, error) {
	var out []IssueRow
	for _, i := range s.issues.List(tx, keep) {
		x, err := s.stores.Get(tx, i.StoreID)
		if err != nil {
			return nil, err
		}
		out = append(out, IssueRow{i, x})
	}
	sort.SliceStable(out, func(a, b int) bool {
		x, y := out[a], out[b]
		if x.Live() != y.Live() {
			return x.Live()
		}
		if x.Live() {
			return x.Due.Before(y.Due)
		}
		return x.EndedAt.After(y.EndedAt)
	})
	return out, nil
}

// IssueFilter narrows the list of issues.
type IssueFilter struct {
	Q, State, Kind string // state: live, late or a status
	Owner          string
}

// Issues lists issues.
func (s *Service) Issues(f IssueFilter) ([]IssueRow, error) {
	var out []IssueRow
	err := s.db.View(func(tx *store.Tx) error {
		rows, err := s.issueRows(tx, func(i Issue) bool {
			if (f.Kind != "" && i.Kind != f.Kind) || (f.Owner != "" && i.Owner != f.Owner) {
				return false
			}
			switch f.State {
			case "":
				return true
			case "live":
				return i.Live()
			case "late":
				return i.Late()
			}
			return i.Status == f.State
		})
		for _, r := range rows {
			if has(r.Number()+" "+r.Text+" "+r.Store.Label(), f.Q) {
				out = append(out, r)
			}
		}
		return err
	})
	return out, err
}

// IssueView is everything on an issue's page.
type IssueView struct {
	IssueRow
	Here    Visit // open visit in the store; ID 0 = none
	History []audit.Entry
}

// IssueByID returns one issue.
func (s *Service) IssueByID(id int64) (IssueView, error) {
	var v IssueView
	err := s.db.View(func(tx *store.Tx) error {
		if _, err := s.issues.Get(tx, id); err != nil {
			return err
		}
		rows, err := s.issueRows(tx, func(i Issue) bool { return i.ID == id })
		if err != nil {
			return err
		}
		v.IssueRow, v.History = rows[0], s.audit.For(tx, "issue", id)
		v.Here, _ = s.visits.First(tx, func(x Visit) bool { return x.StoreID == v.StoreID && x.Status == VisitOpen })
		return nil
	})
	return v, err
}

// Report adds an issue by hand. It belongs to the visit that the actor has open
// in the store, if there is one.
func (s *Service) Report(actor string, storeID int64, text string, due time.Time) (int64, error) {
	if due.Before(Today()) {
		return 0, fault.Invalid("due", "The day is in the past.")
	}
	i := Issue{StoreID: storeID, Kind: KindOther, Text: text, Owner: actor, Due: due, Status: IssueOpen, Seen: 1}
	err := s.db.Update(func(tx *store.Tx) error {
		if _, err := s.stores.Get(tx, storeID); err != nil {
			return err
		}
		if v, found := s.visits.First(tx, func(v Visit) bool { return v.StoreID == storeID && v.Status == VisitOpen && v.Auditor == actor }); found {
			i.VisitID, i.LastID = v.ID, v.ID
		}
		if err := s.issues.Insert(tx, &i); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "reported", "issue", i.ID, text)
	})
	return i.ID, err
}

func (s *Service) changeIssue(actor string, id int64, action, detail string, from []string, change func(tx *store.Tx, i *Issue) error) error {
	return s.db.Update(func(tx *store.Tx) error {
		i, err := s.issues.Get(tx, id)
		if err != nil {
			return err
		}
		allowed := false
		for _, f := range from {
			allowed = allowed || i.Status == f
		}
		if !allowed {
			return fault.Invalid("", "%s is \"%s\". This step is not possible now.", i.Number(), i.StatusText())
		}
		if err := change(tx, &i); err != nil {
			return err
		}
		if err := s.issues.Update(tx, &i); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, action, "issue", id, detail)
	})
}

// Assign changes who solves an issue and until when.
func (s *Service) Assign(actor string, id int64, owner string, due time.Time) error {
	if due.Before(Today()) {
		return fault.Invalid("due", "The day is in the past.")
	}
	return s.changeIssue(actor, id, "assigned", fmt.Sprintf("%s until %s", owner, day(due)), []string{IssueOpen, IssueFixed}, func(_ *store.Tx, i *Issue) error {
		i.Owner, i.Due = owner, due
		return nil
	})
}

// Fix records what was done. The next visit confirms it or opens the issue again.
func (s *Service) Fix(actor string, id int64, note string) error {
	return s.changeIssue(actor, id, "fixed", note, []string{IssueOpen}, func(_ *store.Tx, i *Issue) error {
		i.Status, i.FixNote = IssueFixed, note
		return nil
	})
}

// Drop ends an issue that will not be solved.
func (s *Service) Drop(actor string, id int64, note string) error {
	return s.changeIssue(actor, id, "dropped", note, []string{IssueOpen, IssueFixed}, func(_ *store.Tx, i *Issue) error {
		i.Status, i.FixNote, i.EndedAt, i.EndedBy = IssueDropped, note, time.Now().UTC(), actor
		return nil
	})
}

// Solve confirms an issue that was reported by hand. The actor must be in the
// store. The other kinds are confirmed by the answers of a visit.
func (s *Service) Solve(actor string, id int64) error {
	return s.changeIssue(actor, id, "solved", "seen in the store", []string{IssueOpen, IssueFixed}, func(tx *store.Tx, i *Issue) error {
		if i.Kind != KindOther {
			return fault.Invalid("", "The answers of the next visit decide about this problem.")
		}
		v, found := s.visits.First(tx, func(v Visit) bool { return v.StoreID == i.StoreID && v.Status == VisitOpen && v.Auditor == actor })
		if !found {
			return fault.Invalid("", "Start a visit in this store first. Problems are confirmed on the spot.")
		}
		i.Status, i.EndedAt, i.EndedBy, i.EndVisit = IssueSolved, time.Now().UTC(), actor, v.ID
		return nil
	})
}
