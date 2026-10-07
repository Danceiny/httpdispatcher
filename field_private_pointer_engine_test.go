package httpdispatcher

import (
	"encoding/json"
	"testing"
)

type privatePointerPayload struct {
	CancelTime string `json:"cancelTime"`
}

type privatePointerCarrier struct {
	Public  string                 `json:"public"`
	Private *privatePointerPayload `json:"private,omitempty" apidoc:"HotelCode"`
}

func TestFilterPrivatePointerOmitsJSONField(t *testing.T) {
	data := &privatePointerCarrier{
		Public:  "visible",
		Private: &privatePointerPayload{CancelTime: "internal"},
	}

	filterPrivateFields(data)

	if data.Private != nil {
		t.Fatalf("private pointer must be nil after filtering, got %#v", data.Private)
	}
	payload, err := json.Marshal(data)
	if err != nil {
		t.Fatalf("marshal filtered response: %v", err)
	}
	if got, want := string(payload), `{"public":"visible"}`; got != want {
		t.Fatalf("private field remained in JSON: got %s, want %s", got, want)
	}
}
