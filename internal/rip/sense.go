package rip

// Sense data helpers for fixed (70h/71h) and descriptor (72h/73h) formats.

func senseKey(s []byte) byte {
	if len(s) < 3 {
		return 0
	}
	if s[0]&0x7e == 0x72 || s[0]&0x7e == 0x73 {
		return s[1] & 0x0f
	}
	return s[2] & 0x0f
}

func senseASC(s []byte) byte {
	if len(s) < 13 {
		return 0
	}
	if s[0]&0x7e == 0x72 || s[0]&0x7e == 0x73 {
		return s[2]
	}
	return s[12]
}

func senseASCQ(s []byte) byte {
	if len(s) < 14 {
		return 0
	}
	if s[0]&0x7e == 0x72 || s[0]&0x7e == 0x73 {
		return s[3]
	}
	return s[13]
}
