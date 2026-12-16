//go:build !unix

package claudecode

import "os"

const readFlags = os.O_RDONLY
