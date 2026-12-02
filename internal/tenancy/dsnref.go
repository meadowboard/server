package tenancy

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrUnknownDSNRef is returned for a db_dsn_ref in a form the server does
// not support.
var ErrUnknownDSNRef = errors.New("tenancy: unsupported db_dsn_ref")

// EnvDSNResolver resolves db_dsn_ref values of the form "env:<VARIABLE>"
// by reading that variable through Getenv.
type EnvDSNResolver struct {
	Getenv func(string) string
}

// Resolve returns the connection string a reference points to.
func (r EnvDSNResolver) Resolve(_ context.Context, ref string) (string, error) {
	name, ok := strings.CutPrefix(ref, "env:")
	if !ok || name == "" {
		return "", fmt.Errorf("%w: %q", ErrUnknownDSNRef, ref)
	}
	dsn := r.Getenv(name)
	if dsn == "" {
		return "", fmt.Errorf("tenancy: environment variable %s named by db_dsn_ref is empty", name)
	}
	return dsn, nil
}
