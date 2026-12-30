package convert

import "testing"

func TestValidateRepairReport(t *testing.T) {
	t.Parallel()
	report := []byte(`{"schema_version":1,"format":"stl","before":{"triangles":5},"after":{"triangles":4},"removed_duplicates":1,"removed_degenerate":1,"filled_holes":1,"fill_holes":true,"review_required":false}`)
	type args struct {
		raw  []byte
		n    int
		fill bool
	}
	tests := []struct {
		name    string
		args    args
		wantErr bool
	}{
		{"consistent report", args{report, 4, true}, false},
		{"unexpected closure", args{report, 4, false}, true},
		{"different mesh", args{report, 3, true}, true},
		{"missing details", args{[]byte("{}"), 4, false}, true},
		{"malformed", args{report[:20], 4, true}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validateRepairReport(tt.args.raw, tt.args.n, tt.args.fill); (err != nil) != tt.wantErr {
				t.Errorf("validateRepairReport() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
