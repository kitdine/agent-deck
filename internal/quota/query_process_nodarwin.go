//go:build !darwin

package quota

import "errors"

// The App and its helper run on macOS only. Elsewhere a query left behind by a
// killed command is not recognized, and its group needs no leader after that.
var queryLeader = []string{"/bin/cat"}

var queryGroupMembers = func(int) ([]queryGroupMember, error) { return nil, errors.ErrUnsupported }

// On Linux os.Process itself keeps a signal from a child that was collected.
func awaitClientExit(int) bool { return false }
