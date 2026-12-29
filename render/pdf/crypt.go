package pdf

// The standard security handler, for files that open without a password: many
// data sheets are encrypted only to carry what their maker allows. The key
// is made from the empty password, as every reader does; a file that needs a
// real one is refused.

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rc4"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
)

type crypt struct {
	key              []byte
	streams, strings method
	names            map[Name]method // its filters, which a stream can choose
	meta             bool            // metadata is encrypted too
}

type method int

const (
	plainText method = iota
	rc4Keyed         // with a key for each object
	aesKeyed
	aesWhole // AES-256 with the one key
)

var padding = []byte("\x28\xBF\x4E\x5E\x4E\x75\x8A\x41\x64\x00\x4E\x56\xFF\xFA\x01\x08\x2E\x2E\x00\xB6\xD0\x68\x3E\x80\x2F\x0C\xA9\xFE\x64\x53\x69\x7A")

// unlock prepares reading an encrypted file, as soon as its trailer is known.
func (d *Document) unlock() error {
	if d.trailer["Encrypt"] == nil || d.crypt != nil {
		return nil
	}
	e, ok := d.Resolve(d.trailer["Encrypt"]).(Dict)
	if !ok {
		return ErrEncrypted
	}
	text := func(k Name) []byte { s, _ := d.Resolve(e[k]).(String); return []byte(s) }
	if n, _ := d.Resolve(e["Filter"]).(Name); n != "Standard" {
		return ErrEncrypted
	}
	c := &crypt{meta: true, names: map[Name]method{"Identity": plainText}}
	if v, ok := d.Resolve(e["EncryptMetadata"]).(bool); ok {
		c.meta = v
	}
	v, r, bits := intOr(d, e["V"], 0), intOr(d, e["R"], 0), intOr(d, e["Length"], 40)
	switch v {
	case 1:
		bits = 40
		fallthrough
	case 2:
		c.streams, c.strings = rc4Keyed, rc4Keyed
	case 4, 5:
		filters, _ := d.Resolve(e["CF"]).(Dict)
		for name, o := range filters {
			f, _ := d.Resolve(o).(Dict)
			switch n, _ := d.Resolve(f["CFM"]).(Name); n {
			case "V2":
				c.names[name] = rc4Keyed
			case "AESV2":
				c.names[name] = aesKeyed
			case "AESV3":
				c.names[name] = aesWhole
			case "None":
				c.names[name] = plainText
			}
		}
		pick := func(k Name) (method, bool) {
			n, ok := d.Resolve(e[k]).(Name)
			if !ok {
				n = "Identity"
			}
			m, ok := c.names[n]
			return m, ok
		}
		var ok1, ok2 bool
		if c.streams, ok1 = pick("StmF"); !ok1 {
			return ErrEncrypted
		}
		if c.strings, ok2 = pick("StrF"); !ok2 {
			return ErrEncrypted
		}
		if v == 4 {
			bits = 128
		}
	default:
		return ErrEncrypted
	}
	o, u := text("O"), text("U")
	switch {
	case v == 5 && (r == 5 || r == 6):
		ue := text("UE")
		if len(u) < 48 || len(ue) < 32 {
			return ErrEncrypted
		}
		hash := func(salt []byte) []byte {
			if r == 5 {
				h := sha256.Sum256(salt)
				return h[:]
			}
			return hash6(salt)
		}
		if !bytes.Equal(hash(u[32:40]), u[:32]) {
			return ErrPassword
		}
		b, err := aes.NewCipher(hash(u[40:48]))
		if err != nil {
			return ErrEncrypted
		}
		c.key = make([]byte, 32)
		cipher.NewCBCDecrypter(b, make([]byte, 16)).CryptBlocks(c.key, ue[:32])
	case v < 5 && r >= 2 && r <= 4:
		if len(o) < 32 || len(u) < 16 || bits < 40 || bits > 128 || bits%8 != 0 {
			return ErrEncrypted
		}
		n := bits / 8
		if r == 2 {
			n = 5
		}
		var id []byte
		if a, _ := d.Resolve(d.trailer["ID"]).(Array); len(a) > 0 {
			s, _ := d.Resolve(a[0]).(String)
			id = []byte(s)
		}
		p, _ := numOf(d.Resolve(e["P"]))
		if v, ok := d.Resolve(e["P"]).(int64); ok {
			p = float64(int32(v)) // it may be written without its sign
		}
		h := md5.New()
		h.Write(padding)
		h.Write(o[:32])
		h.Write(binary.LittleEndian.AppendUint32(nil, uint32(int32(p))))
		h.Write(id)
		if r >= 4 && !c.meta {
			h.Write([]byte{255, 255, 255, 255})
		}
		key := h.Sum(nil)
		if r >= 3 {
			for range 50 {
				s := md5.Sum(key[:n])
				key = s[:]
			}
		}
		c.key = key[:n]
		want := bytes.Clone(padding)
		if r == 2 {
			rc4With(c.key, want)
			if len(u) < 32 || !bytes.Equal(want, u[:32]) {
				return ErrPassword
			}
			break
		}
		s := md5.Sum(append(want, id...))
		k := make([]byte, n)
		for i := range 20 {
			for j := range k {
				k[j] = c.key[j] ^ byte(i)
			}
			rc4With(k, s[:])
		}
		if !bytes.Equal(s[:], u[:16]) {
			return ErrPassword
		}
	default:
		return ErrEncrypted
	}
	c.keep(d)
	return nil
}

// keep puts it in use. What was read without it is read again, but for its
// own dictionary, which is never encrypted.
func (c *crypt) keep(d *Document) {
	d.crypt = c
	clear(d.cache)
	clear(d.strms)
	d.lockNum = -1
	if r, ok := d.trailer["Encrypt"].(Ref); ok {
		d.lockNum = r.Num
	}
}

func rc4With(key, b []byte) {
	if c, err := rc4.NewCipher(key); err == nil {
		c.XORKeyStream(b, b)
	}
}

// hash6 is the hash of revision 6 for the empty password (ISO 32000-2,
// algorithm 2.B).
func hash6(salt []byte) []byte {
	h := sha256.Sum256(salt)
	k := h[:]
	for i := 0; ; i++ {
		e := bytes.Repeat(k, 64)
		b, err := aes.NewCipher(k[:16])
		if err != nil {
			return nil
		}
		cipher.NewCBCEncrypter(b, k[16:32]).CryptBlocks(e, e)
		mod := 0
		for _, x := range e[:16] {
			mod += int(x)
		}
		switch mod % 3 {
		case 0:
			s := sha256.Sum256(e)
			k = s[:]
		case 1:
			s := sha512.Sum384(e)
			k = s[:]
		default:
			s := sha512.Sum512(e)
			k = s[:]
		}
		if i >= 63 && int(e[len(e)-1]) <= i-31 {
			return k[:32]
		}
	}
}

// open decrypts what belongs to an object. ok is false if it is damaged.
func (c *crypt) open(m method, b []byte, num, gen int) (out []byte, ok bool) {
	if m == plainText || len(b) == 0 {
		return b, true
	}
	key := c.key
	if m != aesWhole {
		k := append(bytes.Clone(key), byte(num), byte(num>>8), byte(num>>16), byte(gen), byte(gen>>8))
		if m == aesKeyed {
			k = append(k, "sAlT"...)
		}
		s := md5.Sum(k)
		key = s[:min(len(c.key)+5, 16)]
	}
	if m == rc4Keyed {
		out = bytes.Clone(b)
		rc4With(key, out)
		return out, true
	}
	if len(b) < 32 {
		return nil, len(b) == 16
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, false
	}
	whole := len(b)%16 == 0
	out = bytes.Clone(b[16 : len(b)/16*16])
	cipher.NewCBCDecrypter(block, b[:16]).CryptBlocks(out, out)
	if n := int(out[len(out)-1]); whole && n >= 1 && n <= 16 {
		return out[:len(out)-n], true
	}
	return out, false
}

// openAll decrypts the strings in an object.
func (d *Document) openAll(o Object, num, gen int) Object {
	switch v := o.(type) {
	case String:
		b, ok := d.crypt.open(d.crypt.strings, []byte(v), num, gen)
		if !ok {
			d.harm()
		}
		d.spend(len(v))
		return String(b)
	case Array:
		for i := range v {
			v[i] = d.openAll(v[i], num, gen)
		}
	case Dict:
		for k := range v {
			v[k] = d.openAll(v[k], num, gen)
		}
	}
	return o
}

// openStream decrypts a stream's data.
func (d *Document) openStream(s *Stream, num, gen int) {
	kind, _ := d.Resolve(s.Dict["Type"]).(Name)
	if kind == "XRef" || kind == "Metadata" && !d.crypt.meta {
		return
	}
	m := d.crypt.streams
	if f := s.filterNames(); len(f) > 0 && f[0] == "Crypt" {
		name := Name("Identity")
		if p := s.decodeParms(len(f)); p[0] != nil {
			if n, ok := d.Resolve(p[0]["Name"]).(Name); ok {
				name = n
			}
		}
		if known, ok := d.crypt.names[name]; ok {
			m = known
		}
	}
	if m == plainText {
		return
	}
	d.unpack(len(s.Raw))
	b, ok := d.crypt.open(m, s.Raw, num, gen)
	if !ok {
		d.harm()
	}
	s.Raw = b
}
