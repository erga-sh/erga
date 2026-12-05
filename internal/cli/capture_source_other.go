//go:build !unix

package cli

import "os"

const captureReadFlags = os.O_RDONLY
