package table

import (
	"bytes"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/sushvibez/gfx/core/textbuf"
)

// Encodings are the names of those that a file can be read in.
var Encodings = []string{"UTF-8", "UTF-16", "UTF-16 BE", "Windows-1252", "Windows-1250", "Windows-1251", "DOS 850"}

// pages are the letters of the bytes from 0x80 on. Beyond the end of a short
// one a byte is the letter of its own number.
var pages = map[string][]rune{
	"Windows-1252": []rune("€\u0081‚ƒ„…†‡ˆ‰Š‹Œ\u008dŽ\u008f\u0090‘’“”•–—˜™š›œ\u009džŸ"),
	"Windows-1250": []rune("€\u0081‚\u0083„…†‡\u0088‰Š‹ŚŤŽŹ\u0090‘’“”•–—\u0098™š›śťžź" +
		"\u00a0ˇ˘Ł¤Ą¦§¨©Ş«¬\u00ad®Ż°±˛ł´µ¶·¸ąş»Ľ˝ľżŔÁÂĂÄĹĆÇČÉĘËĚÍÎĎĐŃŇÓÔŐÖ×ŘŮÚŰÜÝŢßŕáâăäĺćçčéęëěíîďđńňóôőö÷řůúűüýţ˙"),
	"Windows-1251": []rune("ЂЃ‚ѓ„…†‡€‰Љ‹ЊЌЋЏђ‘’“”•–—\u0098™љ›њќћџ" +
		"\u00a0ЎўЈ¤Ґ¦§Ё©Є«¬\u00ad®Ї°±Ііґµ¶·ё№є»јЅѕїАБВГДЕЖЗИЙКЛМНОПРСТУФХЦЧШЩЪЫЬЭЮЯабвгдежзийклмнопрстуфхцчшщъыьэюя"),
	"DOS 850": []rune("ÇüéâäàåçêëèïîìÄÅÉæÆôöòûùÿÖÜø£Ø×ƒáíóúñÑªº¿®¬½¼¡«»░▒▓│┤ÁÂÀ©╣║╗╝¢¥┐└┴┬├─┼ãÃ╚╔╩╦╠═╬¤ðÐÊËÈıÍÎÏ┘┌█▄¦Ì▀ÓßÔÒõÕµþÞÚÛÙýÝ¯´\u00ad±‗¾¶§÷¸°¨·¹³²■\u00a0"),
}

var errBinary = errors.New("it is not made of text")

// decode makes text of a file's bytes and says what they were taken for. enc
// is one of Encodings, or "" to find out.
func decode(b []byte, enc string) (string, string, error) {
	mark := func(m string) bool { return bytes.HasPrefix(b, []byte(m)) }
	switch enc {
	case "":
		if head := b[:min(len(b), 64<<10)]; !mark("\xff\xfe") && !mark("\xfe\xff") && bytes.IndexByte(head, 0) >= 0 {
			if enc = guess16(head); enc == "" {
				return "", "", errBinary
			}
			return decode(b, enc)
		}
		s, f := textbuf.Decode(b)
		return s, f.Encoding.String(), nil
	case "UTF-8":
		return string(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))), enc, nil
	case "UTF-16":
		if !mark("\xff\xfe") {
			b = append([]byte("\xff\xfe"), b...)
		}
		s, _ := textbuf.Decode(b)
		return s, enc, nil
	case "UTF-16 BE":
		if !mark("\xfe\xff") {
			b = append([]byte("\xfe\xff"), b...)
		}
		s, _ := textbuf.Decode(b)
		return s, enc, nil
	}
	page := pages[enc]
	var s strings.Builder
	s.Grow(len(b) + len(b)/8)
	for _, c := range b {
		if i := int(c) - utf8.RuneSelf; i >= 0 && i < len(page) {
			s.WriteRune(page[i])
		} else {
			s.WriteRune(rune(c))
		}
	}
	return s.String(), enc, nil
}

// guess16 tells UTF-16 without a mark by its zeros: letters of most languages'
// files have one in every other byte.
func guess16(b []byte) string {
	var zeros [2]int
	for i, c := range b {
		if c == 0 {
			zeros[i%2]++
		}
	}
	half := len(b) / 2
	switch {
	case zeros[1] > half/2 && zeros[0] <= half/50:
		return "UTF-16"
	case zeros[0] > half/2 && zeros[1] <= half/50:
		return "UTF-16 BE"
	}
	return ""
}
