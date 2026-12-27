package web

// Job is no port: infrastructure says what it runs.
type Job interface{ Execute(id string) error }

func Once(j Job) error { return j.Execute("once") }
