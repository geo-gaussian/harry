package jailfile

// fakeDirectory is the reusable in-memory Directory seam for parser and
// discovery tests.
type fakeDirectory struct {
	entries map[string][]Entry
	files   map[string][]byte
	dirErr  error
	fileErr error
}

func (f *fakeDirectory) ReadDir(name string) ([]Entry, error) {
	if f.dirErr != nil {
		return nil, f.dirErr
	}
	return f.entries[name], nil
}

func (f *fakeDirectory) ReadFile(name string) ([]byte, error) {
	if f.fileErr != nil {
		return nil, f.fileErr
	}
	return f.files[name], nil
}
