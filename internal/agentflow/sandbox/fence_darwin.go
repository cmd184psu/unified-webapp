//go:build darwin

package sandbox

import "strings"

// Wrap is argv inside the fence. The last rule that fits a path wins.
func (f Fence) Wrap(argv []string) ([]string, error) {
	owners, err := ownersFiles()
	if err != nil {
		return nil, err
	}
	closed, err := subpaths(f.Closed)
	if err != nil {
		return nil, err
	}
	open, err := subpaths(f.Open)
	if err != nil {
		return nil, err
	}
	private, err := subpaths(owners)
	if err != nil {
		return nil, err
	}
	profile := "(version 1)\n(allow default)\n" + noDialogs +
		"(deny file-read* file-write* network-outbound" + closed + ")\n" // a socket is reached like a network
	if open != "" {
		profile += "(allow file-read* file-write*" + open + ")\n"
	}
	profile += "(deny file-read* file-write*" + private + ")\n" +
		"(allow file-read-metadata" + closed + private + ")\n" // a path through a closed folder is looked up part by part
	return append([]string{sandboxExec, "-p", profile}, argv...), nil
}

// subpaths names folders, and all that is in them, in a rule.
func subpaths(folders []string) (string, error) {
	var b strings.Builder
	for _, folder := range folders {
		quoted, err := sbStr(resolved(folder))
		if err != nil {
			return "", err
		}
		b.WriteString(" (subpath " + quoted + ")")
	}
	return b.String(), nil
}
