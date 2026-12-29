package apiwrite

func init() {
	// ManagedResources::forgetLinks() clears a static cache of one PHP process. Go reads the links again each time.
	forget := func(*Unit, *Record) error { return nil }
	RegisterHook("environment_config_link", "saved", forget)
	RegisterHook("environment_config_link", "deleted", forget)
}
