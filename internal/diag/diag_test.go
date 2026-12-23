package diag

import (
	"encoding/json"
	"testing"
)

func TestParseSeverity(t *testing.T) {
	tests := []struct {
		input   string
		want    Severity
		wantErr bool
	}{
		{"low", Low, false},
		{" MEDIUM ", Medium, false},
		{"High", High, false},
		{"critical", 0, true},
		{"", 0, true},
	}
	for _, tt := range tests {
		got, err := ParseSeverity(tt.input)
		if tt.wantErr {
			if err == nil {
				t.Errorf("ParseSeverity(%q) = %v, want error", tt.input, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseSeverity(%q): %v", tt.input, err)
			continue
		}
		if got != tt.want {
			t.Errorf("ParseSeverity(%q) = %v, want %v", tt.input, got, tt.want)
		}
	}
}

func TestSeverityJSONRoundTrip(t *testing.T) {
	for _, want := range []Severity{Low, Medium, High} {
		data, err := json.Marshal(want)
		if err != nil {
			t.Fatalf("Marshal(%v): %v", want, err)
		}
		var got Severity
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("Unmarshal(%s): %v", data, err)
		}
		if got != want {
			t.Errorf("round trip = %v, want %v", got, want)
		}
	}
	if _, err := json.Marshal(Severity(0)); err != nil {
		t.Errorf("marshaling zero severity should not fail: %v", err)
	}
}

func TestSort(t *testing.T) {
	findings := []Finding{
		{Rule: "b", File: "b.go", Line: 1, Column: 1},
		{Rule: "a", File: "a.go", Line: 2, Column: 1},
		{Rule: "a", File: "a.go", Line: 1, Column: 3},
		{Rule: "a", File: "a.go", Line: 1, Column: 1},
	}
	Sort(findings)
	want := []string{"a.go:1:1", "a.go:1:3", "a.go:2:1", "b.go:1:1"}
	for i, f := range findings {
		got := f.File + ":" + itoa(f.Line) + ":" + itoa(f.Column)
		if got != want[i] {
			t.Errorf("position %d = %s, want %s", i, got, want[i])
		}
	}
}

func TestDedupe(t *testing.T) {
	f := Finding{Rule: "r", File: "a.go", Line: 1, Column: 2, Message: "m", Severity: Low}
	got := Dedupe([]Finding{f, f, {Rule: "r2", File: "a.go", Line: 1, Column: 2, Message: "m", Severity: Low}})
	if len(got) != 2 {
		t.Fatalf("Dedupe returned %d findings, want 2: %+v", len(got), got)
	}
}

func TestSummarize(t *testing.T) {
	findings := []Finding{
		{File: "a.go", Severity: High},
		{File: "a.go", Severity: Low},
		{File: "b.go", Severity: Medium},
	}
	got := Summarize(findings)
	if got.Files != 2 || got.Findings != 3 {
		t.Errorf("Summary = %+v, want 2 files and 3 findings", got)
	}
	if got.BySeverity["high"] != 1 || got.BySeverity["medium"] != 1 || got.BySeverity["low"] != 1 {
		t.Errorf("BySeverity = %v", got.BySeverity)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}
