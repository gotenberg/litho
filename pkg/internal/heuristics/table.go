package heuristics

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/gotenberg/litho/pkg/internal/limits"
	"github.com/gotenberg/litho/pkg/models"
)

// lineTolerance is the maximum deviation (in points) for a line to be
// considered horizontal or vertical, and for clustering gridlines.
const lineTolerance = 1.5

// DetectTables analyzes spatial text elements and stroked line segments to
// reconstruct tables from an untagged PDF page.
//
// Strategy:
// Line-based: look for intersecting horizontal/vertical stroked lines that
// form a physical grid, then map text elements into the grid cells.
// Spatial clustering (fallback): when no drawn grid exists, group text
// by Y-coordinate into rows and infer column boundaries from consistent
// X-gaps across multiple rows.
//
// A table of more than maxCells cells ([limits.MaxTableCells]) fails with
// [limits.ErrPageContentTooLarge].
func DetectTables(elements []models.TextElement, lines []models.Line, maxCells int64) ([]models.Table, error) {
	visible := filterVisible(elements)
	if len(visible) < 4 {
		return nil, nil
	}

	if tables, err := detectFromLines(visible, lines, maxCells); err != nil || len(tables) > 0 {
		return tables, err
	}
	return detectFromClustering(visible, maxCells)
}

// filterVisible removes hidden, invisible, and whitespace-only elements.
func filterVisible(elements []models.TextElement) []models.TextElement {
	out := make([]models.TextElement, 0, len(elements))
	for _, el := range elements {
		if !el.Hidden && !el.Invisible && strings.TrimSpace(el.Text) != "" {
			out = append(out, el)
		}
	}
	return out
}

func detectFromLines(elements []models.TextElement, lines []models.Line, maxCells int64) ([]models.Table, error) {
	if len(lines) == 0 {
		return nil, nil
	}

	var hLines, vLines []models.Line
	for _, l := range lines {
		dy := math.Abs(l.Y2 - l.Y1)
		dx := math.Abs(l.X2 - l.X1)
		if dy < lineTolerance && dx > lineTolerance {
			// Horizontal. Normalise so X1 < X2, snap Y.
			if l.X1 > l.X2 {
				l.X1, l.X2 = l.X2, l.X1
			}
			avg := (l.Y1 + l.Y2) / 2
			l.Y1, l.Y2 = avg, avg
			hLines = append(hLines, l)
		} else if dx < lineTolerance && dy > lineTolerance {
			// Vertical. Normalise so Y1 < Y2, snap X.
			if l.Y1 > l.Y2 {
				l.Y1, l.Y2 = l.Y2, l.Y1
			}
			avg := (l.X1 + l.X2) / 2
			l.X1, l.X2 = avg, avg
			vLines = append(vLines, l)
		}
	}

	if len(hLines) < 2 || len(vLines) < 2 {
		return nil, nil
	}

	// Cluster gridlines by coordinate.
	hYs := clusterFloats(lineYs(hLines), lineTolerance*2)
	vXs := clusterFloats(lineXs(vLines), lineTolerance*2)

	if len(hYs) < 2 || len(vXs) < 2 {
		return nil, nil
	}

	// Sort Y descending (PDF Y grows upward → visual top-to-bottom).
	sort.Sort(sort.Reverse(sort.Float64Slice(hYs)))
	sort.Float64s(vXs)

	numRows := len(hYs) - 1
	numCols := len(vXs) - 1
	grid, err := newTableGrid(numRows, numCols, maxCells)
	if err != nil {
		return nil, err
	}

	for _, el := range elements {
		r := findRowDesc(el.Y, hYs)
		c := findColAsc(el.X, vXs)
		if r >= 0 && c >= 0 {
			grid.add(r, c, el.Text)
		}
	}

	bbox := [4]float64{vXs[0], hYs[len(hYs)-1], vXs[len(vXs)-1], hYs[0]}
	return []models.Table{{Rows: grid.rows(), BBox: bbox}}, nil
}

func lineYs(lines []models.Line) []float64 {
	ys := make([]float64, len(lines))
	for i, l := range lines {
		ys[i] = l.Y1
	}
	return ys
}

func lineXs(lines []models.Line) []float64 {
	xs := make([]float64, len(lines))
	for i, l := range lines {
		xs[i] = l.X1
	}
	return xs
}

// findRowDesc finds the first row that holds y in a descending-sorted Y slice,
// or -1. Row r spans hYs[r+1] (bottom) to hYs[r] (top).
func findRowDesc(y float64, hYs []float64) int {
	r := sort.Search(len(hYs)-1, func(r int) bool { return y >= hYs[r+1]-lineTolerance })
	if r < len(hYs)-1 && y <= hYs[r]+lineTolerance {
		return r
	}
	return -1
}

// findColAsc finds the first column that holds x in an ascending-sorted X
// slice, or -1. Column c spans vXs[c] to vXs[c+1].
func findColAsc(x float64, vXs []float64) int {
	c := sort.Search(len(vXs)-1, func(c int) bool { return x < vXs[c+1]+lineTolerance })
	if c < len(vXs)-1 && x >= vXs[c]-lineTolerance {
		return c
	}
	return -1
}

func detectFromClustering(elements []models.TextElement, maxCells int64) ([]models.Table, error) {
	medFS := medianFontSize(elements)
	if medFS < 1 {
		medFS = 12
	}

	rows := clusterByY(elements, medFS*0.4)

	// Keep only rows with ≥2 elements (single-element rows can't define columns).
	multi := make([][]models.TextElement, 0, len(rows))
	for _, row := range rows {
		if len(row) >= 2 {
			multi = append(multi, row)
		}
	}
	if len(multi) < 2 {
		return nil, nil
	}

	boundaries := findColumnBoundaries(multi, medFS*2.0)
	if len(boundaries) < 1 {
		return nil, nil
	}

	numCols := len(boundaries) + 1
	grid, err := newTableGrid(len(multi), numCols, maxCells)
	if err != nil {
		return nil, err
	}

	var minX, minY, maxX, maxY float64
	minX, minY = math.MaxFloat64, math.MaxFloat64
	maxX, maxY = -math.MaxFloat64, -math.MaxFloat64

	for r, row := range multi {
		for _, el := range row {
			col := columnFor(el.X, boundaries)
			grid.add(r, col, el.Text)

			if el.X < minX {
				minX = el.X
			}
			if el.X > maxX {
				maxX = el.X
			}
			if el.Y < minY {
				minY = el.Y
			}
			if el.Y > maxY {
				maxY = el.Y
			}
		}
	}

	return []models.Table{{
		Rows: grid.rows(),
		BBox: [4]float64{minX, minY, maxX, maxY},
	}}, nil
}

// clusterByY groups elements into rows by Y proximity (top-to-bottom). It sorts
// elements, whose array the rows share.
func clusterByY(elements []models.TextElement, tolerance float64) [][]models.TextElement {
	sort.Slice(elements, func(i, j int) bool {
		return elements[i].Y > elements[j].Y // descending Y = visual top first
	})

	var rows [][]models.TextElement
	first := 0 // of the row being read
	for i := range elements {
		if math.Abs(elements[i].Y-elements[first].Y) > tolerance {
			rows = append(rows, elements[first:i:i])
			first = i
		}
	}
	rows = append(rows, elements[first:])

	// Sort each row left-to-right.
	for _, r := range rows {
		sort.Slice(r, func(i, j int) bool {
			return r[i].X < r[j].X
		})
	}
	return rows
}

// findColumnBoundaries examines intra-row X gaps across all rows and returns
// the X positions that consistently separate columns.
func findColumnBoundaries(rows [][]models.TextElement, gapThreshold float64) []float64 {
	var allGaps []float64
	for _, row := range rows {
		for i := 0; i < len(row)-1; i++ {
			gap := row[i+1].X - row[i].X
			if gap > gapThreshold {
				allGaps = append(allGaps, (row[i].X+row[i+1].X)/2)
			}
		}
	}
	if len(allGaps) == 0 {
		return nil
	}

	reach := gapThreshold * 0.5
	clusters := clusterFloats(allGaps, reach)
	sort.Float64s(clusters)

	// counts holds, for each cluster, the rows with a gap within reach of it,
	// and last the row counted last, from 1.
	counts := make([]int, len(clusters))
	last := make([]int, len(clusters))
	for r, row := range rows {
		for i := 0; i < len(row)-1; i++ {
			if row[i+1].X-row[i].X <= gapThreshold {
				continue
			}
			mid := float64((row[i].X + row[i+1].X) / 2)
			count := func(k int) bool {
				if math.Abs(mid-clusters[k]) < reach {
					if last[k] != r+1 {
						last[k] = r + 1
						counts[k]++
					}
					return true
				}
				return false
			}
			at := sort.SearchFloat64s(clusters, mid)
			for k := at; k < len(clusters) && count(k); k++ {
			}
			for k := at - 1; k >= 0 && count(k); k-- {
			}
		}
	}

	// Keep boundaries appearing in ≥40% of rows (minimum 2).
	minCount := max(int(float64(len(rows))*0.4), 2)

	var kept []float64
	for k, boundary := range clusters {
		if counts[k] >= minCount {
			kept = append(kept, boundary)
		}
	}
	return kept
}

// columnFor returns the 0-based column index for a given X position, among
// ascending boundaries.
func columnFor(x float64, boundaries []float64) int {
	return sort.Search(len(boundaries), func(i int) bool { return x < boundaries[i] })
}

// tableGrid gathers the text of a table's cells.
type tableGrid struct {
	cells [][]string
	// joined holds the text of the cells that hold several elements, by row
	// and column.
	joined map[[2]int]*strings.Builder
}

// newTableGrid returns the empty grid of rows by cols cells, or the refusal of
// one of more than maxCells.
func newTableGrid(rows, cols int, maxCells int64) (*tableGrid, error) {
	if int64(rows)*int64(cols) > maxCells {
		return nil, fmt.Errorf("%w: a table of %d rows by %d columns has more than %d cells", limits.ErrPageContentTooLarge, rows, cols, maxCells)
	}
	g := &tableGrid{cells: make([][]string, rows), joined: make(map[[2]int]*strings.Builder)}
	for r := range g.cells {
		g.cells[r] = make([]string, cols)
	}
	return g, nil
}

// add puts text, which is not empty, after what the cell holds, a space
// between them.
func (g *tableGrid) add(r, c int, text string) {
	cell := &g.cells[r][c]
	if *cell == "" {
		*cell = text
		return
	}
	b := g.joined[[2]int{r, c}]
	if b == nil {
		b = new(strings.Builder)
		b.WriteString(*cell)
		g.joined[[2]int{r, c}] = b
	}
	b.WriteByte(' ')
	b.WriteString(text)
}

// rows returns the text of the cells, row by row.
func (g *tableGrid) rows() [][]string {
	for at, b := range g.joined {
		g.cells[at[0]][at[1]] = b.String()
	}
	return g.cells
}

func medianFontSize(elements []models.TextElement) float64 {
	sizes := make([]float64, len(elements))
	for i, el := range elements {
		sizes[i] = el.FontSize
	}
	sort.Float64s(sizes)
	return sizes[len(sizes)/2]
}

// clusterFloats merges a slice of values into cluster centres. Adjacent
// sorted values within tolerance are averaged together.
func clusterFloats(vals []float64, tolerance float64) []float64 {
	if len(vals) == 0 {
		return nil
	}
	sort.Float64s(vals)

	var clusters []float64
	sum := vals[0]
	count := 1

	for i := 1; i < len(vals); i++ {
		if vals[i]-vals[i-1] <= tolerance {
			sum += vals[i]
			count++
		} else {
			clusters = append(clusters, sum/float64(count))
			sum = vals[i]
			count = 1
		}
	}
	clusters = append(clusters, sum/float64(count))
	return clusters
}
