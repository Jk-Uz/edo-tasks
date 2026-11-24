package dashboard

import (
	"fmt"
	"strconv"
)

func sprintf(format string, a ...any) string { return fmt.Sprintf(format, a...) }

func itoa(n int) string { return strconv.Itoa(n) }
