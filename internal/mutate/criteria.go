package mutate

import (
	"context"
	"net/http"
	"slices"

	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/store"
)

// MaxCriteria is how many acceptance criteria an item may have
// (specs/mutations/addCriterion.md).
const MaxCriteria = 50

// criteriaPayload is item.updated for criteria: changes.criteria maps a
// criterion id to its old and new value, null when it did not exist.
type criteriaPayload struct {
	Changes map[string]map[string]fieldChange `json:"changes"`
	Version int64                             `json:"version"`
}

// criterionValue is a criterion as an event shows it.
type criterionValue struct {
	Text string `json:"text"`
	Met  bool   `json:"met"`
}

func emitCriterion(ctx context.Context, m *Mutation, it store.Item, id string, from, to any) error {
	version, err := m.Tx.UpdateItem(ctx, it.ID, store.ItemChanges{}, m.Now)
	if err != nil {
		return err
	}
	return m.Emit(ctx, "item.updated", itemSubject(it), criteriaPayload{
		Changes: map[string]map[string]fieldChange{"criteria": {id: {From: from, To: to}}},
		Version: version,
	})
}

// findCriterion returns the index of the criterion in it, or -1.
func findCriterion(it store.Item, id string) int {
	return slices.IndexFunc(it.Criteria, func(c store.Criterion) bool { return c.ID == id })
}

type addCriterionArgs struct {
	CriterionID string `json:"criterion_id"`
	ItemID      string `json:"item_id"`
	Text        string `json:"text"`
}

// addCriterion implements specs/mutations/addCriterion.md.
func addCriterion(ctx context.Context, m *Mutation) error {
	var a addCriterionArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	a.Text = domain.NormalizeText(a.Text)
	if !domain.TextLengthBetween(a.Text, 1, 500) {
		return InvalidArg("/text")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	if len(it.Criteria) >= MaxCriteria {
		return m.Reject("item.criteria_limit")
	}
	if taken, err := m.Tx.EntityIDTaken(ctx, "item_criteria", a.CriterionID); err != nil {
		return err
	} else if taken {
		return &Rejection{HTTPStatus: http.StatusBadRequest, ReasonKey: "mutation.id_conflict", Detail: "/criterion_id"}
	}
	if err := m.Tx.AddCriterion(ctx, it.ID, store.Criterion{ID: a.CriterionID, Text: a.Text}, m.Now); err != nil {
		return err
	}
	return emitCriterion(ctx, m, it, a.CriterionID, nil, criterionValue{Text: a.Text})
}

type updateCriterionArgs struct {
	ItemID      string `json:"item_id"`
	CriterionID string `json:"criterion_id"`
	Fields      struct {
		Text *string `json:"text"`
		Met  *bool   `json:"met"`
	} `json:"fields"`
}

// updateCriterion implements specs/mutations/updateCriterion.md.
func updateCriterion(ctx context.Context, m *Mutation) error {
	var a updateCriterionArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	if a.Fields.Text != nil {
		*a.Fields.Text = domain.NormalizeText(*a.Fields.Text)
		if !domain.TextLengthBetween(*a.Fields.Text, 1, 500) {
			return InvalidArg("/fields/text")
		}
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	i := findCriterion(it, a.CriterionID)
	if i < 0 {
		return NotFound("criterion")
	}
	was := it.Criteria[i]
	if base := m.Request.Base; base != nil && base.ItemVersion != nil && *base.ItemVersion < it.Version {
		changed, err := m.Tx.CriterionChangedSince(ctx, it.ID, *base.ItemVersion, was.ID, author(m))
		if err != nil {
			return err
		}
		if changed {
			return &Conflict{SubjectID: it.ID, Current: map[string]any{"criteria": it.Criteria, "version": it.Version}}
		}
	}
	next := was
	if a.Fields.Text != nil {
		next.Text = *a.Fields.Text
	}
	if a.Fields.Met != nil {
		next.Met = *a.Fields.Met
	}
	if next == was {
		return nil
	}
	if err := m.Tx.UpdateCriterion(ctx, it.ID, next, m.Now); err != nil {
		return err
	}
	return emitCriterion(ctx, m, it, was.ID, criterionValue{Text: was.Text, Met: was.Met}, criterionValue{Text: next.Text, Met: next.Met})
}

type removeCriterionArgs struct {
	ItemID      string `json:"item_id"`
	CriterionID string `json:"criterion_id"`
}

// removeCriterion implements specs/mutations/removeCriterion.md.
func removeCriterion(ctx context.Context, m *Mutation) error {
	var a removeCriterionArgs
	if err := m.DecodeArgs(&a); err != nil {
		return InvalidArg("")
	}
	it, err := lockItem(ctx, m, a.ItemID)
	if err != nil {
		return err
	}
	i := findCriterion(it, a.CriterionID)
	if i < 0 {
		return nil // already gone
	}
	was := it.Criteria[i]
	if err := m.Tx.RemoveCriterion(ctx, it.ID, was.ID); err != nil {
		return err
	}
	return emitCriterion(ctx, m, it, was.ID, criterionValue{Text: was.Text, Met: was.Met}, nil)
}
