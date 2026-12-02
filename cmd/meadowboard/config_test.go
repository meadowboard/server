package main

import "testing"

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    config
		wantErr bool
	}{
		{
			name: "defaults",
			env:  map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp"},
			want: config{ListenAddr: ":8080", ControlPlaneURL: "postgres://cp", MigrateOnStart: true},
		},
		{
			name: "everything set",
			env:  map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_LISTEN_ADDR": "127.0.0.1:9000", "MB_MIGRATE_ON_START": "false"},
			want: config{ListenAddr: "127.0.0.1:9000", ControlPlaneURL: "postgres://cp", MigrateOnStart: false},
		},
		{name: "missing control plane", env: map[string]string{}, wantErr: true},
		{name: "bad boolean", env: map[string]string{"MB_CONTROL_PLANE_URL": "postgres://cp", "MB_MIGRATE_ON_START": "maybe"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadConfig(func(k string) string { return tt.env[k] })
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("config = %+v, want %+v", got, tt.want)
			}
		})
	}
}
