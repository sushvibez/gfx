package table

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// maxSum is how many chosen cells are added up: it is done while the pointer
// is dragged.
const maxSum = 200_000

// summed is what the chosen cells were added up for.
type summed struct {
	data *Data
	turn int // counts the orders
	a, b cell
	says string
}

// sum says what the chosen cells come to, if there are several and some are
// numbers: "3 numbers, sum 12.5".
func (v *view) sum() string {
	a, b := v.block()
	// The numbers of one whole row are of different kinds.
	if !v.on || a == b || a.row == b.row && a.col == 0 && b.col == v.data.Cols-1 {
		v.added = summed{}
		return ""
	}
	b.row = min(b.row, len(v.order)-1)
	if s := &v.added; s.data == v.data && s.turn == v.orders && s.a == a && s.b == b {
		return s.says
	}
	v.added = summed{v.data, v.orders, a, b, ""}
	if (b.row-a.row+1)*(b.col-a.col+1) > maxSum {
		return ""
	}
	total, digits, numbers, others := 0.0, 0, 0, 0
	for i := a.row; i <= b.row; i++ {
		row := int(v.order[i])
		for c := a.col; c <= b.col; c++ {
			if v.hidden[c] {
				continue
			}
			s := strings.TrimSpace(v.data.Cell(row, c))
			if s == "" {
				continue
			}
			x, ok := v.data.Number(row, c)
			if _, day := v.data.Date(row, c); !ok || day || strings.HasSuffix(s, "%") {
				others++
				continue
			}
			numbers++
			total += x
			digits = max(digits, decimals(x))
		}
	}
	if numbers < 2 || math.IsInf(total, 0) || math.IsNaN(total) {
		return ""
	}
	says := count(numbers, "number") + ", sum " + strconv.FormatFloat(total, 'f', digits, 64)
	if others > 0 { // 1,200 or "2 pcs" may be meant as one
		says += fmt.Sprintf(". Not counted: %s with something else", count(others, "cell"))
	}
	v.added.says = says
	return says
}

// decimals is how many places a number has after the point, so that 0.1 and
// 0.2 are 0.3. More than nine are a matter of binary fractions.
func decimals(x float64) int {
	s := strconv.FormatFloat(x, 'f', -1, 64)
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return min(len(s)-i-1, 9)
	}
	return 0
}
