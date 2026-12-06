package clientconfig

import "testing"

func TestResolveWindowsRegistryDirectoryOnlyExpandsUserProfile(t *testing.T) {
	const home = `C:\Users\CodexTest`
	tests := []struct {
		name      string
		value     string
		valueType uint32
		want      string
		valid     bool
	}{
		{name: "REG_SZ absolute", value: `C:\AIXIM\Codex`, valueType: windowsRegistryString, want: `C:\AIXIM\Codex`, valid: true},
		{name: "REG_EXPAND_SZ user profile", value: `%USERPROFILE%\AIXIM\Codex`, valueType: windowsRegistryExpandString, want: home + `\AIXIM\Codex`, valid: true},
		{name: "case-insensitive profile token", value: `%UserProfile%\AIXIM`, valueType: windowsRegistryExpandString, want: home + `\AIXIM`, valid: true},
		{name: "other expansion remains unknown", value: `%APPDATA%\AIXIM`, valueType: windowsRegistryExpandString},
		{name: "REG_SZ expansion remains unknown", value: `%USERPROFILE%\AIXIM`, valueType: windowsRegistryString},
		{name: "parent segment remains unknown", value: `%USERPROFILE%\..\Other`, valueType: windowsRegistryExpandString},
		{name: "relative path remains unknown", value: `AIXIM\Codex`, valueType: windowsRegistryString},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, valid := resolveWindowsRegistryDirectory(tt.value, tt.valueType, home)
			if valid != tt.valid || got != tt.want {
				t.Fatalf("resolveWindowsRegistryDirectory(%q) = (%q, %v), want (%q, %v)", tt.value, got, valid, tt.want, tt.valid)
			}
		})
	}
}
