package git

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
)

// Old is a file as a commit has it.
type Old struct {
	Commit        // of which only Hash and Subject are known
	Data   []byte // as it is stored, with git's own line ends
	Size   int64
	None   bool // that commit does not have it, or has something else there
	// Large: it has more than the limit. Data is empty.
	Large bool
	// Filter is the name of the filter that makes the file in the folder of
	// what is stored, such as "lfs". It would have to run: Data is empty.
	Filter string
}

// Old reads a file as a commit has it, named as git's commands take it. path
// is from the folder Dir. Nothing is started for it but git, whatever
// the repository names.
func (r Repo) Old(commit, path string, limit int64) (o Old, err error) {
	b, err := r.Run("", "log", "-z", "-1", "--no-walk", logFormat, "--end-of-options", commit+"^{commit}", "--")
	if x := new(exitError); errors.As(err, &x) {
		return o, errors.New("there is no commit " + commit)
	} else if err != nil {
		return o, err
	}
	c, err := commits(b)
	if err != nil || len(c) != 1 {
		return o, errors.New("there is no commit " + commit)
	}
	o.Commit = c[0]
	path = filepath.ToSlash(path)
	if b, err = r.Run("", "ls-tree", "-z", "-l", o.Hash, "--", path); err != nil {
		return o, err
	}
	// "100644 blob 5626ab...    1234\tdocs/a.md"
	head, _, _ := strings.Cut(string(b), "\t")
	f := strings.Fields(head)
	if len(f) != 4 || f[1] != "blob" || f[0] == "120000" { // a link
		o.None = true
		return o, nil
	}
	if o.Size, err = strconv.ParseInt(f[3], 10, 64); err != nil {
		return o, err
	}
	return r.blob(o, path, f[2], limit)
}

// blob reads what is stored for a file, whose size is known. path is from the
// folder Dir.
func (r Repo) blob(o Old, path, hash string, limit int64) (Old, error) {
	if o.Size > limit {
		o.Large = true
		return o, nil
	}
	b, err := r.Run("", "check-attr", "-z", "filter", "--", path)
	if err != nil {
		return o, err
	}
	if a := fields(b); len(a) == 3 && a[2] != "unspecified" && a[2] != "unset" && a[2] != "set" {
		for _, how := range []string{"smudge", "clean", "process"} {
			if r.setting("filter."+a[2]+"."+how) != "" {
				o.Filter = a[2]
				return o, nil
			}
		}
	}
	o.Data, err = r.Run("", "cat-file", "blob", hash)
	return o, err
}
