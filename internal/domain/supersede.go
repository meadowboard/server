package domain

import "encoding/json"

// ProposedChange is a mutation held in a proposal.
type ProposedChange struct {
	Name string
	Args json.RawMessage
}

// Supersedes reports whether a newer proposal replaces an older open one
// from the same proposer, acting for the same principal, on the same item
// (specs/mutations/createProposal.md, Superseding). It does when both set
// the same thing, so approving the older one could only be undone by the
// newer one: the same non-commutative mutation, the same custom field, the
// same comment, or for updateItemFields every field of the older one.
func Supersedes(newer, older ProposedChange) bool {
	if newer.Name != older.Name {
		return false
	}
	switch newer.Name {
	case "setStatus", "assign", "moveItem", "deleteItem", "setConfidential":
		return true
	case "updateItemFields":
		var n, o struct {
			Fields map[string]json.RawMessage `json:"fields"`
		}
		if json.Unmarshal(newer.Args, &n) != nil || json.Unmarshal(older.Args, &o) != nil || len(o.Fields) == 0 {
			return false
		}
		for k := range o.Fields {
			if _, ok := n.Fields[k]; !ok {
				return false
			}
		}
		return true
	case "setCustomFieldValue":
		var n, o struct {
			App string `json:"app"`
			Key string `json:"key"`
		}
		if json.Unmarshal(newer.Args, &n) != nil || json.Unmarshal(older.Args, &o) != nil {
			return false
		}
		return n.App == o.App && n.Key == o.Key
	case "editComment":
		var n, o struct {
			CommentID string `json:"comment_id"`
		}
		if json.Unmarshal(newer.Args, &n) != nil || json.Unmarshal(older.Args, &o) != nil {
			return false
		}
		return n.CommentID != "" && n.CommentID == o.CommentID
	}
	return false
}
