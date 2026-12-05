package profile

func read(dir string) (Profile, error)          { return Profile{}, nil }
func refresh(dir string) (Profile, bool, error) { return Profile{}, false, nil }
func load(dir string) (Profile, bool)           { return Profile{}, false }
func (p Profile) brief() string                 { return "" }
func (p Profile) summary() string               { return "" }
