package domain

// Finding is one place where the code leaves the model.
type Finding struct {
	Rule string
	At   Place
	Text string

	pkg string // by its path in the repository
}
