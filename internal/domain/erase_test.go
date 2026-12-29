package domain

import "testing"

func TestErasePersonPayload(t *testing.T) {
	for _, tc := range []struct{ eventType, payload, want string }{
		{"actor.created", `{"actor":{"id":"a","kind":"human","display_name":"Ada"}}`, `{"actor":{"display_name":"","id":"a","kind":"human"}}`},
		{"invitation.created", `{"email":"ada@example.org","role":"guest"}`, `{"email":"","role":"guest"}`},
		{"view.created", `{"view":{"name":"Ada's","description":"Mine","filter":{"all":[{"field":"field:note","op":"eq","value":"secret"}]},"layout":"list"}}`,
			`{"view":{"description":"","filter":{"all":[]},"layout":"list","name":""}}`},
		{"view.updated", `{"changes":{"name":{"from":"Ada's","to":"Ada"},"filter":{"from":{"all":[]},"to":{"field":"field:note","op":"eq","value":"secret"}},"layout":{"from":"list","to":"board"}},"version":2}`,
			`{"changes":{"filter":{"from":{"all":[]},"to":{"all":[]}},"layout":{"from":"list","to":"board"},"name":{"from":"","to":""}},"version":2}`},
		{"item.created", `{"item":{"title":"Work"}}`, `{"item":{"title":"Work"}}`},
	} {
		got, err := ErasePersonPayload(tc.eventType, []byte(tc.payload))
		if err != nil || string(got) != tc.want {
			t.Errorf("%s = %s, %v, want %s", tc.eventType, got, err, tc.want)
		}
	}
}
