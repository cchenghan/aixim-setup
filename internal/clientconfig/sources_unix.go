//go:build !windows && !darwin

package clientconfig

func extraDirectories(variable, home string) []directoryDeclaration {
	if !validDirectoryVariable(variable) {
		return nil
	}
	return shellDirectoryDeclarations(variable, home)
}
