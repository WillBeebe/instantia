// This is the intentionally incorrect candidate for the calendar exercise.
package before

import (
	"fmt"
	"os"
	"time"
)

func Format(input string) (string, error) {
	t, err := time.Parse(time.RFC3339, input)
	if err != nil {
		return "", err
	}
	return t.UTC().Format(time.DateOnly), nil
}

func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	result, err := Format(os.Args[1])
	if err != nil {
		os.Exit(1)
	}
	fmt.Println(result)
}
