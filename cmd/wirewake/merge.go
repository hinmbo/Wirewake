package main

// moveDetails carries a device's note and tags over to its new address, unless
// that one already has its own, and clears them from the old one.
func moveDetails(n *notes, t *tags, old, now string) {
	if text := n.get(old); text != "" {
		if n.get(now) == "" {
			n.set(now, text)
		}
		n.set(old, "")
	}
	if list := t.of(old); len(list) > 0 {
		if len(t.of(now)) == 0 {
			t.set(now, list)
		}
		t.set(old, nil)
	}
}
