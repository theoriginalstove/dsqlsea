package opts

import (
	"encoding/json"
	"testing"
)

func TestValidateOptsDynamicUnfilteredMutation(t *testing.T) {
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "unset_is_valid", value: ""},
		{name: "allow_is_valid", value: "allow"},
		{name: "warn_is_valid", value: "warn"},
		{name: "error_is_valid", value: "error"},
		{name: "unknown_value_is_rejected", value: "deny", wantErr: true},
		{name: "wrong_case_is_rejected", value: "Error", wantErr: true},
		{name: "boolean_like_value_is_rejected", value: "true", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limit := int32(1)
			options := &Options{
				QueryParameterLimit:       &limit,
				DynamicUnfilteredMutation: tt.value,
			}
			err := ValidateOpts(options)
			if tt.wantErr && err == nil {
				t.Fatalf("expected an error for %q, got none", tt.value)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error for %q: %v", tt.value, err)
			}
		})
	}
}

func TestOptionsDynamicUnfilteredMutationJSONKey(t *testing.T) {
	var options Options
	if err := json.Unmarshal([]byte(`{"dynamic_unfiltered_mutation": "error"}`), &options); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if options.DynamicUnfilteredMutation != "error" {
		t.Errorf("DynamicUnfilteredMutation = %q, want %q", options.DynamicUnfilteredMutation, "error")
	}
}
