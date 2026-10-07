package httpdispatcher

import (
	"testing"
)

// Helper to make pointers
func ptr[T any](v T) *T { return &v }

type DefaultBasicPtr struct {
	Count   *int  `default:"1"`
	Enabled *bool `default:"true"`
}

type InnerDefault struct {
	X *int `default:"7"`
}

type OuterDefault struct {
	In *InnerDefault
}

type DefaultStringPtr struct {
	Name *string `default:"guest"`
}

// Test: nil pointers get defaults; existing non-nil values are preserved
func TestFillDefaults_PointerBasic_NilGetsDefault(t *testing.T) {
	d := DefaultBasicPtr{}
	FillDefaultValues(&d)

	if d.Count == nil || *d.Count != 1 {
		t.Fatalf("Count default not applied: got %v", d.Count)
	}
	if d.Enabled == nil || *d.Enabled != true {
		t.Fatalf("Enabled default not applied: got %v", d.Enabled)
	}
}

// Test: explicit zero values on non-nil pointers are preserved, not overwritten
func TestFillDefaults_PointerBasic_ExplicitZeroPreserved(t *testing.T) {
	d := DefaultBasicPtr{Count: ptr(0), Enabled: ptr(false)}
	FillDefaultValues(&d)

	if d.Count == nil || *d.Count != 0 {
		t.Fatalf("Count zero should be preserved, got %v", d.Count)
	}
	if d.Enabled == nil || *d.Enabled != false {
		t.Fatalf("Enabled false should be preserved, got %v", d.Enabled)
	}
}

// Test: non-zero pointer values remain untouched
func TestFillDefaults_PointerBasic_NonZeroUntouched(t *testing.T) {
	d := DefaultBasicPtr{Count: ptr(5), Enabled: ptr(true)}
	FillDefaultValues(&d)

	if d.Count == nil || *d.Count != 5 {
		t.Fatalf("Count 5 should remain, got %v", d.Count)
	}
	if d.Enabled == nil || *d.Enabled != true {
		t.Fatalf("Enabled true should remain, got %v", d.Enabled)
	}
}

// Test: nested struct pointer initializes only when inner has defaults, and applies them
func TestFillDefaults_NestedStructPointer_DefaultInit(t *testing.T) {
	o := OuterDefault{}
	FillDefaultValues(&o)

	if o.In == nil {
		t.Fatalf("Inner struct pointer should be initialized")
	}
	if o.In.X == nil || *o.In.X != 7 {
		t.Fatalf("Inner default X should be 7, got %v", o.In.X)
	}

	// If inner exists and X already set, defaults should not override
	o2 := OuterDefault{In: &InnerDefault{X: ptr(2)}}
	FillDefaultValues(&o2)
	if o2.In == nil || o2.In.X == nil || *o2.In.X != 2 {
		t.Fatalf("Existing inner value should be preserved, got %v", o2.In.X)
	}
}

// Test: pointer string defaults: nil -> default; empty string (zero) -> default; non-empty preserved
func TestFillDefaults_PointerString(t *testing.T) {
	// nil -> default
	s1 := DefaultStringPtr{}
	FillDefaultValues(&s1)
	if s1.Name == nil || *s1.Name != "guest" {
		t.Fatalf("Name default not applied for nil, got %v", s1.Name)
	}

	// empty string -> default
	empty := ""
	s2 := DefaultStringPtr{Name: &empty}
	FillDefaultValues(&s2)
	if s2.Name == nil || *s2.Name != "guest" {
		t.Fatalf("Name default not applied for empty string, got %v", s2.Name)
	}

	// non-empty preserved
	s3 := DefaultStringPtr{Name: ptr("Alice")}
	FillDefaultValues(&s3)
	if s3.Name == nil || *s3.Name != "Alice" {
		t.Fatalf("Name should be preserved, got %v", s3.Name)
	}
}

// --- Additional nested struct cases ---

// TestCopyFields_BodyValuePreserved verifies that body parameters take precedence over header fields.
// Regression test: Session-Id HTTP header was overwriting body sessionId (hotel mapping session),
// causing 404 on listSupplierHotelMappingRows polls.
func TestCopyFields_BodyValuePreserved(t *testing.T) {
	type Header struct {
		SessionId string `json:"sessionId"`
		Currency  string `json:"currency"`
	}
	type Req struct {
		SessionId string `json:"sessionId"`
		Currency  string `json:"currency"`
		Other     string `json:"other"`
	}

	from := Header{SessionId: "header-trace-id", Currency: "USD"}
	to := Req{SessionId: "body-session-id"} // body set sessionId; currency is zero

	CopyFields(&from, &to)

	if to.SessionId != "body-session-id" {
		t.Errorf("sessionId overwritten by header: got %q, want %q", to.SessionId, "body-session-id")
	}
	if to.Currency != "USD" {
		t.Errorf("currency not filled from header: got %q, want %q", to.Currency, "USD")
	}
	if to.Other != "" {
		t.Errorf("unexpected Other value: %q", to.Other)
	}
}

// Non-pointer nested struct should be recursively processed and defaults applied
type OuterNonPtr struct {
	In InnerDefault
}

func TestFillDefaults_NestedStruct_NonPointer(t *testing.T) {
	o := OuterNonPtr{}
	FillDefaultValues(&o)
	if o.In.X == nil || *o.In.X != 7 {
		t.Fatalf("Inner non-pointer default X should be 7, got %v", o.In.X)
	}
}

// Multi-level nested: ensure pointer initialization occurs when immediate struct has defaults,
// and deeper nested struct defaults are applied through recursion
type LevelC struct {
	Y *bool `default:"true"`
}

type LevelB struct {
	Z *int   `default:"2"`
	C LevelC // non-pointer nested struct
}

type LevelA struct {
	B *LevelB // pointer to struct
}

func TestFillDefaults_MultiLevelNested(t *testing.T) {
	a := LevelA{}
	FillDefaultValues(&a)
	if a.B == nil {
		t.Fatalf("LevelB pointer should be initialized because it has defaults")
	}
	if a.B.Z == nil || *a.B.Z != 2 {
		t.Fatalf("LevelB.Z default should be 2, got %v", a.B.Z)
	}
	if a.B.C.Y == nil || *a.B.C.Y != true {
		t.Fatalf("LevelC.Y default should be true, got %v", a.B.C.Y)
	}
}

// Nested struct with non-pointer string default inside should be applied when empty
type InnerStringDefault struct {
	Title string `default:"guest"`
}

type OuterStringDefault struct {
	In InnerStringDefault
}

func TestFillDefaults_NestedStruct_NonPointerStringDefault(t *testing.T) {
	o := OuterStringDefault{}
	FillDefaultValues(&o)
	if o.In.Title != "guest" {
		t.Fatalf("Inner non-pointer string default should be 'guest', got %q", o.In.Title)
	}

	// Non-empty should be preserved
	o2 := OuterStringDefault{In: InnerStringDefault{Title: "admin"}}
	FillDefaultValues(&o2)
	if o2.In.Title != "admin" {
		t.Fatalf("Inner string should be preserved, got %q", o2.In.Title)
	}
}
