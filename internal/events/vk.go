package events

// A key's own character, for the sessions where the keyboard layout cannot say
// what was typed.

// charForVK says what a key would type on the layout every Windows machine has
// before a language is chosen: letters, digits, space and the common
// punctuation. It is the fallback for a session where the layout cannot answer -
// a hosted runner decodes nothing through ToUnicode - and it is only ever
// consulted after the layout has had its say, so a real keyboard is never
// second-guessed.
func charForVK(vk uint32, shift bool) (rune, bool) {
	switch {
	case vk >= 0x41 && vk <= 0x5A:
		c := rune('a' + (vk - 0x41))
		if shift {
			c -= 32
		}
		return c, true
	case vk >= 0x30 && vk <= 0x39:
		// The digit on the key, not the symbol above it: a step that says
		// "Type 4821" is right where "Type $*@!" is a different instruction.
		return rune('0' + (vk - 0x30)), true
	case vk == 0x20:
		return ' ', true
	}
	plain := map[uint32]rune{
		0xBA: ';', 0xBB: '=', 0xBC: ',', 0xBD: '-', 0xBE: '.', 0xBF: '/',
		0xC0: '`', 0xDB: '[', 0xDC: '\\', 0xDD: ']', 0xDE: '\'',
	}
	shifted := map[uint32]rune{
		0xBA: ':', 0xBB: '+', 0xBC: '<', 0xBD: '_', 0xBE: '>', 0xBF: '?',
		0xC0: '~', 0xDB: '{', 0xDC: '|', 0xDD: '}', 0xDE: '"',
	}
	if shift {
		c, ok := shifted[vk]
		return c, ok
	}
	c, ok := plain[vk]
	return c, ok
}
