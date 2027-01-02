package regions

// Summary has the same name as countries.Summary, so both get their
// package's name in TypeScript.
type Summary struct {
	Name    string `json:"name"`
	Members int    `json:"members"`
}
