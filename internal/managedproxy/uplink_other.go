//go:build !windows

package managedproxy

import "context"

// PhysicalInterface returns "" on non-Windows hosts where default system routing applies.
func PhysicalInterface(context.Context) string {
	return ""
}
