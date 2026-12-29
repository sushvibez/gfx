package pdf

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// What another library made of "en-GB" as object 3, for the empty password.
var locked = []struct{ name, dict, text, o, u, ue string }{
	{"RC4 with 40 bits", "/V 1 /R 2 /Length 40", "6f23a64d8f",
		"c92422687facee686e373f10b5c7d04738053152f7e2ee30e11c69ec442576ab",
		"004f9fdff5d3dc5c2bd075e63dc8372850861349569a34e0b9f465db7ee65a4a", ""},
	{"RC4 with 128 bits", "/V 2 /R 3 /Length 128", "cdb03bb62f",
		"566fa873ee33c797cd3b904fdadf814afa34df9a38f6ed41b984e2c6da2aa6f5",
		"99e53d6b314600b71fc3494ccb3ba29d28bf4e5e4e758a4164004e56fffa0108", ""},
	{"AES with 128 bits", "/V 4 /R 4 /Length 128 /CF << /StdCF << /CFM /AESV2 /Length 16 >> >> /StmF /StdCF /StrF /StdCF",
		"9f25e76527d05a40781fcbd9e85cd976658cabe78356f3546e32b8f85f04b6b3",
		"566fa873ee33c797cd3b904fdadf814afa34df9a38f6ed41b984e2c6da2aa6f5",
		"99e53d6b314600b71fc3494ccb3ba29d28bf4e5e4e758a4164004e56fffa0108", ""},
	{"AES with 256 bits, revision 5", "/V 5 /R 5 /Length 256 /CF << /StdCF << /CFM /AESV3 /Length 32 >> >> /StmF /StdCF /StrF /StdCF",
		"76b949c8955c18cd393b1ab86274a95b51268e0eec3c5717af9ad89b99b4b959",
		"14904e703b239d970eb401db63b991b5ab55563010e13ff37a3a67aa1f93fc19631aeb120be6f3c94f83d07f4dd173ab",
		"5a4bed5c18f720503248abd50fedaef73ec2c84dc702adad9b6745381c8c4366310928f383e4198f6f0be501d7228b4b",
		"09eec3cdc3d91d8923695523be5772e16ecd9f44130e3ee840ad348ee720221c"},
	{"AES with 256 bits", "/V 5 /R 6 /Length 256 /CF << /StdCF << /CFM /AESV3 /Length 32 >> >> /StmF /StdCF /StrF /StdCF",
		"de0408633310c2f4bd4d5bcd393da29c5c3aedd885c62b77b6e6fb88f6d7c86a",
		"76924c80ba4f443d88540c5f917645ed8c123cf72df65ec7cd4bb530e6dcda8280121eb2286c46c7b2b6970bd1630cb0",
		"795a6ff5428c0cec47e7bb0fa8a6c320e682b916ea5bd14623f06059fc2cbd47a1b66033c3a44f1c01b4644eb91db2a8",
		"4aca8e2d13ad022452b40573916522c720405935eb2885a83fd3a16184034589"},
}

// lockedFile has the text as a string or as a stream in object 3.
func lockedFile(i int, asStream bool) []byte {
	l := locked[i]
	three := "[<" + l.text + ">]"
	if asStream {
		raw, _ := hex.DecodeString(l.text)
		three = stream("", string(raw))
	}
	b := file("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [4 0 R] /Count 1 >>", three,
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] >>",
		fmt.Sprintf("<< /Filter /Standard %s /P 4294967292 /O <%s> /U <%s> /UE <%s> >>", l.dict, l.o, l.u, l.ue))
	return bytes.Replace(b, []byte("/Root 1 0 R"), []byte("/Root 1 0 R /Encrypt 5 0 R /ID [<6531643935613431643866383232313862623266633465306338373832343466> <00>]"), 1)
}

func TestEncryptedWithoutAPassword(t *testing.T) {
	for i, l := range locked {
		for _, cut := range []bool{false, true} { // the second time without its table
			for _, asStream := range []bool{false, true} {
				b := lockedFile(i, asStream)
				if cut {
					b = bytes.Replace(b, []byte("startxref"), []byte("startnone"), 1)
				}
				d, err := Load(b)
				if err != nil {
					t.Errorf("%s: %v", l.name, err)
					continue
				}
				got := ""
				switch o := d.Resolve(Ref{Num: 3}).(type) {
				case Array:
					s, _ := o[0].(String)
					got = string(s)
				case *Stream:
					data, _ := o.Decode()
					got = string(data)
				}
				if got != "en-GB" || d.Damaged() {
					t.Errorf("%s, stream %v, no table %v: %q", l.name, asStream, cut, got)
				}
			}
		}
		// Another password: the hash it is checked with is another one.
		b := bytes.Replace(lockedFile(i, false), []byte("/U <"+l.u[:2]), []byte("/U <ff"), 1)
		if _, err := Load(b); !errors.Is(err, ErrPassword) {
			t.Errorf("%s with a password: %v", l.name, err)
		}
	}
}

func TestDamagedLocks(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	for i := range locked {
		whole := lockedFile(i, i%2 == 0)
		from := bytes.Index(whole, []byte("5 0 obj"))
		for range 300 {
			b := bytes.Clone(whole)
			for range 1 + rnd.Intn(3) {
				at := from + rnd.Intn(len(b)-from)
				if rnd.Intn(4) == 0 {
					b = append(b[:at:at], b[min(at+rnd.Intn(30), len(b)):]...)
				} else {
					b[at] = byte(rnd.Intn(256))
				}
				from = min(from, len(b)-1)
			}
			look2(b)
		}
	}
}

// TestEncryptedByOthers reads the files that a script prints which has
// another library encrypt them: PDF_SCRIPT is a Python script that prints a
// name and a size and then the file in base64, for each.
func TestEncryptedByOthers(t *testing.T) {
	script := os.Getenv("PDF_SCRIPT")
	if script == "" {
		t.Skip("only by hand")
	}
	out, err := exec.Command("python", script).Output()
	if err != nil {
		t.Fatal(err)
	}
	name, data := "", ""
	try := func() {
		if data == "" {
			return
		}
		b, err := base64.StdEncoding.DecodeString(data)
		if err != nil {
			t.Fatal(name, err)
		}
		data = ""
		d, err := Load(b)
		if name == "secret" {
			if !errors.Is(err, ErrPassword) {
				t.Error(name, err)
			}
			return
		}
		if err != nil {
			t.Error(name, err)
			return
		}
		img, lacks := drawPage(t, d, 0, 2)
		wantColor(t, img, 10, 10, red)
		root, _ := d.Resolve(d.trailer["Root"]).(Dict)
		fmt.Printf("%s: %q %q\n", name, root["Lang"], lacks)
		for _, m := range regexp.MustCompile(`/(Lang|O|U|UE) <([0-9a-f]+)>`).FindAllStringSubmatch(string(b), -1) {
			fmt.Println(" ", m[1], m[2])
		}
	}
	for l := range strings.Lines(string(out)) {
		l = strings.TrimSpace(l)
		if n, _, ok := strings.Cut(l, " "); ok {
			try()
			name = n
		} else {
			data += l
		}
	}
	try()
}
