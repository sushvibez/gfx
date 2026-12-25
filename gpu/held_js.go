package gpu

// Held is always empty in a browser, which keeps no count.
func (i *Instance) Held() string { return "" }
