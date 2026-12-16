//go:build !unix

package codex

import "os"

const readFlags = os.O_RDONLY
