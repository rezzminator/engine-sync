package paths

import (
	"context"
	"io"
	"testing"
)

func TestStartGroup(t *testing.T) {
	group, err := StartGroup(context.Background(), "/", []string{"SAID=yes"}, "/bin/sh", "-c", `read -r line; echo "$SAID $line"; echo no >&2`)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(group.Stdin, "asked\n"); err != nil {
		t.Fatal(err)
	}
	answer := make([]byte, len("yes asked\n"))
	_, err = io.ReadFull(group.Stdout, answer)
	// A read to the end of the other stream: the program is done with both.
	rest, restErr := io.ReadAll(group.Stdout)
	group.Stop()
	if err != nil || restErr != nil || len(rest) != 0 || string(answer) != "yes asked\n" || group.Complaint() != "no\n" {
		t.Fatalf("answer %q (%v), rest %q (%v), complaint %q", answer, err, rest, restErr, group.Complaint())
	}
}
