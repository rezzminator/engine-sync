package reconcile

// SetMoveFile swaps the move --adopt uses, for a test of a refused move; the
// returned func restores it.
func SetMoveFile(move func(from, to string) error) func() {
	previous := moveFile
	moveFile = move
	return func() { moveFile = previous }
}
