package postgres

import "testing"

func TestExpectedAdminRole(t *testing.T) {
	const poolerHost = "aws-1-ap-south-1.pooler.supabase.com"
	const projectRef = "abcdefghijklmnopqrst"

	tests := []struct {
		name    string
		appEnv  string
		host    string
		port    uint16
		login   string
		want    string
		wantErr bool
	}{
		{
			name:   "local administrator",
			appEnv: "local",
			host:   "127.0.0.1",
			port:   5433,
			login:  "postgres",
			want:   "postgres",
		},
		{
			name:   "direct hosted administrator",
			appEnv: "hosted",
			host:   "db.example.com",
			port:   5432,
			login:  "postgres",
			want:   "postgres",
		},
		{
			name:   "Supabase session pooler administrator",
			appEnv: "hosted",
			host:   poolerHost,
			port:   5432,
			login:  "postgres." + projectRef,
			want:   "postgres",
		},
		{
			name:    "runtime role rejected",
			appEnv:  "hosted",
			host:    "db.example.com",
			port:    5432,
			login:   "steppilot_app",
			wantErr: true,
		},
		{
			name:    "pooler runtime role rejected",
			appEnv:  "hosted",
			host:    poolerHost,
			port:    5432,
			login:   "steppilot_app." + projectRef,
			wantErr: true,
		},
		{
			name:    "transaction pooler rejected",
			appEnv:  "hosted",
			host:    poolerHost,
			port:    6543,
			login:   "postgres." + projectRef,
			wantErr: true,
		},
		{
			name:    "missing project reference",
			appEnv:  "hosted",
			host:    poolerHost,
			port:    5432,
			login:   "postgres",
			wantErr: true,
		},
		{
			name:    "empty project reference",
			appEnv:  "hosted",
			host:    poolerHost,
			port:    5432,
			login:   "postgres.",
			wantErr: true,
		},
		{
			name:    "invalid project reference",
			appEnv:  "hosted",
			host:    poolerHost,
			port:    5432,
			login:   "postgres.invalid.ref",
			wantErr: true,
		},
		{
			name:   "unrelated hostname is not normalized",
			appEnv: "hosted",
			host:   "pooler.supabase.com.example.org",
			port:   5432,
			login:  "postgres." + projectRef,
			want:   "postgres." + projectRef,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := expectedAdminRole(
				tt.appEnv,
				tt.host,
				tt.port,
				tt.login,
			)

			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if got != tt.want {
				t.Fatalf(
					"expected role %q, got %q",
					tt.want,
					got,
				)
			}
		})
	}
}
