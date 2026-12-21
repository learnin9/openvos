package api

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/go-pdf/fpdf"
)

const pdfVolumeRows = 2000

var errPDFFont = errors.New("缺少 PDF 字体，Debian 请安装 fonts-droid-fallback 和 fonts-dejavu-core")

type pdfGlyph struct {
	font  string
	width float64
}

type pdfTextRun struct {
	font, text string
	width      float64
}

type pdfReport struct {
	dir         string
	job         callExport
	headers     []string
	widths      []float64
	font        []byte
	latinFont   []byte
	glyphs      map[rune]pdfGlyph
	pdf         *fpdf.Fpdf
	row, volume int
	firstPath   string
	zipFile     *os.File
	archive     *zip.Writer
}

func newPDFReport(dir string, job callExport, headers []string) (*pdfReport, error) {
	path := "/usr/share/fonts/truetype/droid/DroidSansFallbackFull.ttf"
	latinPath := "/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf"
	if runtime.GOOS == "windows" {
		path = filepath.Join(os.Getenv("WINDIR"), "Fonts", "simhei.ttf")
		latinPath = filepath.Join(os.Getenv("WINDIR"), "Fonts", "arial.ttf")
	}
	font, err := os.ReadFile(path)
	if err != nil {
		return nil, errPDFFont
	}
	latinFont, err := os.ReadFile(latinPath)
	if err != nil {
		return nil, errPDFFont
	}
	r := &pdfReport{dir: dir, job: job, headers: headers, font: font, latinFont: latinFont, glyphs: make(map[rune]pdfGlyph)}
	if job.Scope == "customer" {
		r.widths = []float64{17, 36, 34, 34, 34, 12, 21, 21, 22, 22, 12, 16}
	} else {
		r.widths = []float64{13, 25, 25, 25, 25, 17, 17, 17, 18, 19, 16, 19, 12, 16, 17}
	}
	r.startVolume()
	return r, r.pdf.Error()
}

func (r *pdfReport) startVolume() {
	r.volume++
	r.row = 0
	p := fpdf.New("L", "mm", "A4", "")
	r.pdf = p
	p.SetTitle("OpenVOS 呼叫明细", true)
	p.SetCreationDate(r.job.Created)
	p.SetMargins(8, 8, 8)
	p.SetAutoPageBreak(false, 0)
	p.AddUTF8FontFromBytes("CN", "", r.font)
	p.AddUTF8FontFromBytes("Latin", "", r.latinFont)
	p.SetHeaderFunc(func() {
		p.SetFont("CN", "", 15)
		title := "客户计费明细"
		if r.job.Scope == "carrier" {
			title = "运营商成本明细"
		}
		p.CellFormat(0, 9, title, "", 1, "L", false, 0, "")
		period := strings.Replace(r.job.Period, "~", " 至 ", 1)
		info := fmt.Sprintf("账期 %s    时区 UTC+08:00    第 %d 卷    任务 %d", period, r.volume, r.job.ID)
		r.drawLine(9, p.GetY()+3.5, r.wrap(info, 281)[0])
		p.Ln(8)
		p.SetFillColor(232, 239, 245)
		p.SetDrawColor(210, 221, 230)
		r.draw(r.headers, true)
	})
	p.SetFooterFunc(func() {
		line := r.wrap(fmt.Sprintf("第 %d 页", p.PageNo()), 281)[0]
		x := 289.0
		for _, run := range line {
			x -= run.width
		}
		r.drawLine(x, 203, line)
	})
	p.AddPage()
}

// Droid Sans Fallback 主要覆盖中日韩字形，数字与拉丁文本使用独立字体。
func (r *pdfReport) glyph(ch rune) pdfGlyph {
	if glyph, ok := r.glyphs[ch]; ok {
		return glyph
	}
	font := "Latin"
	if unicode.In(ch, unicode.Han, unicode.Hangul, unicode.Hiragana, unicode.Katakana, unicode.Bopomofo) ||
		(ch >= 0x3000 && ch <= 0x303f) || (ch >= 0xff01 && ch <= 0xffef) {
		font = "CN"
	}
	r.pdf.SetFont(font, "", 8)
	glyph := pdfGlyph{font: font, width: r.pdf.GetStringWidth(string(ch))}
	r.glyphs[ch] = glyph
	return glyph
}

func (r *pdfReport) wrap(value string, maxWidth float64) [][]pdfTextRun {
	var lines [][]pdfTextRun
	var line []pdfTextRun
	var start int
	var font string
	var runWidth, lineWidth float64
	for offset, ch := range value {
		glyph := r.glyph(ch)
		breakLine := lineWidth > 0 && lineWidth+glyph.width > maxWidth
		if offset > start && (breakLine || glyph.font != font) {
			line = append(line, pdfTextRun{font, value[start:offset], runWidth})
			start, runWidth = offset, 0
		}
		if breakLine {
			lines = append(lines, line)
			line, lineWidth = nil, 0
		}
		font = glyph.font
		runWidth += glyph.width
		lineWidth += glyph.width
	}
	if start < len(value) {
		line = append(line, pdfTextRun{font, value[start:], runWidth})
	}
	return append(lines, line)
}

func (r *pdfReport) drawLine(x, y float64, line []pdfTextRun) {
	for _, run := range line {
		r.pdf.SetFont(run.font, "", 8)
		r.pdf.Text(x, y, run.text)
		x += run.width
	}
}

func (r *pdfReport) draw(row []string, header bool) {
	p := r.pdf
	const lineHeight = 3.8
	lines := 1
	wrapped := make([][][]pdfTextRun, len(row))
	for i, v := range row {
		width := r.widths[i] - 2
		if day, clock, ok := strings.Cut(v, " "); ok && !header && i >= 2 && i <= 4 {
			wrapped[i] = append(r.wrap(day, width), r.wrap(clock, width)...)
		} else {
			wrapped[i] = r.wrap(v, width)
		}
		lines = max(lines, len(wrapped[i]))
	}
	height := float64(lines)*lineHeight + 1.6
	if !header && p.GetY()+height > 198 {
		p.AddPage()
	}
	x, y := p.GetXY()
	for i, contents := range wrapped {
		w := r.widths[i]
		style := "D"
		if header {
			style = "DF"
		}
		p.Rect(x, y, w, height, style)
		for n, line := range contents {
			r.drawLine(x+1, y+3.5+float64(n)*lineHeight, line)
		}
		x += w
	}
	p.SetXY(8, y+height)
}

func (r *pdfReport) write(row []string) error {
	if r.row == pdfVolumeRows {
		if err := r.writeVolume(); err != nil {
			return err
		}
		r.startVolume()
	}
	for i, value := range row {
		row[i] = strings.Map(func(ch rune) rune {
			if ch < 32 || ch == 127 {
				return ' '
			}
			return ch
		}, value)
	}
	r.draw(row, false)
	r.row++
	return r.pdf.Error()
}

func (r *pdfReport) writeVolume() error {
	if r.volume == 1 {
		r.firstPath = filepath.Join(r.dir, "calls.pdf")
		first, err := os.OpenFile(r.firstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		return errors.Join(r.pdf.Output(first), first.Close())
	}
	if r.archive == nil {
		file, err := os.OpenFile(filepath.Join(r.dir, "calls.zip"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		r.zipFile, r.archive = file, zip.NewWriter(file)
		first, err := os.Open(r.firstPath)
		if err != nil {
			return err
		}
		defer first.Close()
		target, err := r.zipEntry(1)
		if err != nil {
			return err
		}
		if _, err = io.Copy(target, first); err != nil {
			return err
		}
		if err = first.Close(); err != nil {
			return err
		}
		if err = os.Remove(r.firstPath); err != nil {
			return err
		}
	}
	target, err := r.zipEntry(r.volume)
	if err != nil {
		return err
	}
	return r.pdf.Output(target)
}

func (r *pdfReport) zipEntry(volume int) (io.Writer, error) {
	return r.archive.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("calls-%04d.pdf", volume), Method: zip.Store, Modified: r.job.Created.Truncate(time.Second)})
}

func (r *pdfReport) finish() (string, error) {
	if err := r.writeVolume(); err != nil {
		return "", err
	}
	if r.archive == nil {
		return r.firstPath, nil
	}
	return r.zipFile.Name(), errors.Join(r.archive.Close(), r.zipFile.Close())
}

func (r *pdfReport) close() {
	if r.zipFile != nil {
		_ = r.zipFile.Close()
	}
}
