package proc

import "errors"

// ErrExecUnsupported is returned by ExecSelf on platforms that do not support
// in-place process image replacement (non-Unix). Callers handle it by printing
// an explicit re-run notice.
var ErrExecUnsupported = errors.New("in-place exec unsupported on this platform")
