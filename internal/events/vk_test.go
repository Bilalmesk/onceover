package events

import "testing"

// The keyboard layout cannot always say what was typed - a hosted runner decodes
// nothing through ToUnicode - so the key's own character is the fallback. This
// is the difference between a guide that says Type "INVOICE 4821" and one that
// never mentions the typing at all.
func TestCharForVK(t *testing.T) {
	cases := []struct {
		vk    uint32
		shift bool
		want  rune
		ok    bool
	}{
		{0x49, false, 'i', true}, // I
		{0x49, true, 'I', true},  // shift+I
		{0x4E, true, 'N', true},  // N
		{0x34, false, '4', true}, // 4
		{0x34, true, '4', true},  // shift+4 is still the 4 key
		{0x20, false, ' ', true}, // space
		{0xBD, false, '-', true}, // minus
		{0xBD, true, '_', true},  // shift+minus
		{0x0D, false, 0, false},  // Enter is not a character
		{0xA2, false, 0, false},  // left control is not a character
		{0x70, false, 0, false},  // F1 is not a character
	}
	for _, c := range cases {
		got, ok := charForVK(c.vk, c.shift)
		if ok != c.ok || (ok && got != c.want) {
			t.Fatalf("vk 0x%x shift=%v: got %q,%v want %q,%v", c.vk, c.shift, got, ok, c.want, c.ok)
		}
	}
}

// A run of keys turns into the words a person typed, which is what the guide
// says in a step.
func TestKeysSpellTheTypedText(t *testing.T) {
	keys := []uint32{0x49, 0x4E, 0x56, 0x4F, 0x49, 0x43, 0x45, 0x20, 0x34, 0x38, 0x32, 0x31}
	var got []rune
	for _, vk := range keys {
		c, ok := charForVK(vk, true) // the runner types in capitals
		if !ok {
			t.Fatalf("vk 0x%x did not become a character", vk)
		}
		got = append(got, c)
	}
	if string(got) != "INVOICE 4821" {
		t.Fatalf("the keys spell %q, want INVOICE 4821", string(got))
	}
}
