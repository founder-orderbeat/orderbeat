// Package qr makes QR codes (byte mode, error correction level L), for the
// signed code that must be printed on e-invoices.
package qr

import "errors"

// Per version 1..40, level L.
var eccPerBlock = [41]int{0, 7, 10, 15, 20, 26, 18, 20, 24, 30, 18, 20, 24, 26, 30, 22, 24, 28, 30, 28, 28, 28, 28, 30, 30, 26, 28, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30, 30}
var blockCount = [41]int{0, 1, 1, 1, 1, 1, 2, 2, 2, 2, 4, 4, 4, 4, 4, 6, 6, 6, 6, 7, 8, 8, 9, 9, 10, 12, 12, 12, 13, 14, 15, 16, 17, 18, 19, 19, 20, 21, 22, 24, 25}

// rawBits is how many data and correction bits a version holds.
func rawBits(v int) int {
	n := (16*v+128)*v + 64
	if v >= 2 {
		a := v/7 + 2
		n -= (25*a-10)*a - 55
		if v >= 7 {
			n -= 36
		}
	}
	return n
}

func dataBytes(v int) int { return rawBits(v)/8 - eccPerBlock[v]*blockCount[v] }

type grid struct {
	v, size int
	dark    [][]bool
	fixed   [][]bool
}

// Encode returns the code as rows of modules, true meaning dark.
func Encode(data []byte) ([][]bool, error) {
	v := 1
	for ; v <= 40; v++ {
		countBits := 8
		if v >= 10 {
			countBits = 16
		}
		if 4+countBits+8*len(data) <= 8*dataBytes(v) {
			break
		}
	}
	if v > 40 {
		return nil, errors.New("qr: too much data")
	}
	var bits []bool
	put := func(x, n int) {
		for i := n - 1; i >= 0; i-- {
			bits = append(bits, x>>i&1 == 1)
		}
	}
	put(4, 4)
	if v >= 10 {
		put(len(data), 16)
	} else {
		put(len(data), 8)
	}
	for _, b := range data {
		put(int(b), 8)
	}
	room := 8 * dataBytes(v)
	put(0, min(4, room-len(bits)))
	put(0, (8-len(bits)%8)%8)
	for pad := 0xEC; len(bits) < room; pad ^= 0xEC ^ 0x11 {
		put(pad, 8)
	}
	words := make([]byte, len(bits)/8)
	for i, on := range bits {
		if on {
			words[i/8] |= 1 << (7 - i%8)
		}
	}
	words = addECC(words, v)

	g := newGrid(v)
	g.drawFunctions()
	g.drawWords(words)
	best, low := 0, -1
	for m := 0; m < 8; m++ {
		g.mask(m)
		g.drawFormat(m)
		if p := g.penalty(); low < 0 || p < low {
			best, low = m, p
		}
		g.mask(m) // undo
	}
	g.mask(best)
	g.drawFormat(best)
	return g.dark, nil
}

func gfMul(x, y byte) byte {
	z := 0
	for i := 7; i >= 0; i-- {
		z = z<<1 ^ z>>7*0x11D
		z ^= int(y>>i&1) * int(x)
	}
	return byte(z)
}

func addECC(data []byte, v int) []byte {
	nb, ecc := blockCount[v], eccPerBlock[v]
	raw := rawBits(v) / 8
	short := nb - raw%nb
	shortLen := raw / nb
	// The generator polynomial.
	div := make([]byte, ecc)
	div[ecc-1] = 1
	root := byte(1)
	for i := 0; i < ecc; i++ {
		for j := range div {
			div[j] = gfMul(div[j], root)
			if j+1 < ecc {
				div[j] ^= div[j+1]
			}
		}
		root = gfMul(root, 2)
	}
	var blocks, eccs [][]byte
	k := 0
	for i := 0; i < nb; i++ {
		n := shortLen - ecc
		if i >= short {
			n++
		}
		d := data[k : k+n]
		k += n
		rem := make([]byte, ecc)
		for _, b := range d {
			f := b ^ rem[0]
			copy(rem, rem[1:])
			rem[ecc-1] = 0
			for j := range rem {
				rem[j] ^= gfMul(div[j], f)
			}
		}
		blocks, eccs = append(blocks, d), append(eccs, rem)
	}
	var out []byte
	for i := 0; i <= shortLen-ecc; i++ {
		for _, b := range blocks {
			if i < len(b) {
				out = append(out, b[i])
			}
		}
	}
	for i := 0; i < ecc; i++ {
		for _, e := range eccs {
			out = append(out, e[i])
		}
	}
	return out
}

func newGrid(v int) *grid {
	g := &grid{v: v, size: v*4 + 17}
	for i := 0; i < g.size; i++ {
		g.dark = append(g.dark, make([]bool, g.size))
		g.fixed = append(g.fixed, make([]bool, g.size))
	}
	return g
}

func (g *grid) set(x, y int, dark bool) {
	g.dark[y][x], g.fixed[y][x] = dark, true
}

func abs(x int) int { return max(x, -x) }

func (g *grid) drawFunctions() {
	for i := 0; i < g.size; i++ {
		g.set(6, i, i%2 == 0)
		g.set(i, 6, i%2 == 0)
	}
	for _, c := range [][2]int{{3, 3}, {g.size - 4, 3}, {3, g.size - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				x, y := c[0]+dx, c[1]+dy
				if d := max(abs(dx), abs(dy)); x >= 0 && x < g.size && y >= 0 && y < g.size {
					g.set(x, y, d != 2 && d != 4)
				}
			}
		}
	}
	if g.v >= 2 {
		n := g.v/7 + 2
		step := 26
		if g.v != 32 {
			step = (g.v*4 + n*2 + 1) / (n*2 - 2) * 2
		}
		pos := []int{6}
		for i := n - 2; i >= 0; i-- {
			pos = append(pos, g.size-7-i*step)
		}
		for i, cx := range pos {
			for j, cy := range pos {
				if (i == 0 && j == 0) || (i == 0 && j == n-1) || (i == n-1 && j == 0) {
					continue
				}
				for dy := -2; dy <= 2; dy++ {
					for dx := -2; dx <= 2; dx++ {
						g.set(cx+dx, cy+dy, max(abs(dx), abs(dy)) != 1)
					}
				}
			}
		}
	}
	g.drawFormat(0) // keeps its place
	if g.v >= 7 {
		rem := g.v
		for i := 0; i < 12; i++ {
			rem = rem<<1 ^ rem>>11*0x1F25
		}
		bits := g.v<<12 | rem
		for i := 0; i < 18; i++ {
			on := bits>>i&1 == 1
			a, b := g.size-11+i%3, i/3
			g.set(a, b, on)
			g.set(b, a, on)
		}
	}
}

func (g *grid) drawFormat(mask int) {
	data := 1<<3 | mask // 1 = level L
	rem := data
	for i := 0; i < 10; i++ {
		rem = rem<<1 ^ rem>>9*0x537
	}
	bits := (data<<10 | rem) ^ 0x5412
	on := func(i int) bool { return bits>>i&1 == 1 }
	for i := 0; i <= 5; i++ {
		g.set(8, i, on(i))
	}
	g.set(8, 7, on(6))
	g.set(8, 8, on(7))
	g.set(7, 8, on(8))
	for i := 9; i < 15; i++ {
		g.set(14-i, 8, on(i))
	}
	for i := 0; i < 8; i++ {
		g.set(g.size-1-i, 8, on(i))
	}
	for i := 8; i < 15; i++ {
		g.set(8, g.size-15+i, on(i))
	}
	g.set(8, g.size-8, true)
}

func (g *grid) drawWords(w []byte) {
	i := 0
	for right := g.size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < g.size; vert++ {
			for j := 0; j < 2; j++ {
				x, y := right-j, vert
				if (right+1)&2 == 0 {
					y = g.size - 1 - vert
				}
				if !g.fixed[y][x] && i < len(w)*8 {
					g.dark[y][x] = w[i/8]>>(7-i%8)&1 == 1
					i++
				}
			}
		}
	}
}

func (g *grid) mask(m int) {
	for y := 0; y < g.size; y++ {
		for x := 0; x < g.size; x++ {
			if g.fixed[y][x] {
				continue
			}
			var hit bool
			switch m {
			case 0:
				hit = (x+y)%2 == 0
			case 1:
				hit = y%2 == 0
			case 2:
				hit = x%3 == 0
			case 3:
				hit = (x+y)%3 == 0
			case 4:
				hit = (x/3+y/2)%2 == 0
			case 5:
				hit = x*y%2+x*y%3 == 0
			case 6:
				hit = (x*y%2+x*y%3)%2 == 0
			case 7:
				hit = ((x+y)%2+x*y%3)%2 == 0
			}
			g.dark[y][x] = g.dark[y][x] != hit
		}
	}
}

// penalty scores how hard the pattern is to read; lower is better.
func (g *grid) penalty() int {
	p, dark := 0, 0
	for a := 0; a < g.size; a++ {
		for _, at := range []func(int) bool{
			func(i int) bool { return g.dark[a][i] }, func(i int) bool { return g.dark[i][a] },
		} {
			run := 0
			for i := 0; i < g.size; i++ {
				if i > 0 && at(i) == at(i-1) {
					run++
				} else {
					run = 1
				}
				if run == 5 {
					p += 3
				} else if run > 5 {
					p++
				}
			}
			for i := 0; i+11 <= g.size; i++ {
				bits := 0
				for k := 0; k < 11; k++ {
					bits <<= 1
					if at(i + k) {
						bits |= 1
					}
				}
				if bits == 0b10111010000 || bits == 0b00001011101 {
					p += 40
				}
			}
		}
	}
	for y := 0; y < g.size; y++ {
		for x := 0; x < g.size; x++ {
			c := g.dark[y][x]
			if c {
				dark++
			}
			if x > 0 && y > 0 && c == g.dark[y-1][x] && c == g.dark[y][x-1] && c == g.dark[y-1][x-1] {
				p += 3
			}
		}
	}
	total := g.size * g.size
	return p + abs(dark*20-total*10)/total*10
}
