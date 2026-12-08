//go:build ignore

// gen_icons.go 从源 logo 图（PNG/JPG）裁剪透明圆角 squircle，生成：
//   - assets/logo.png                  (512x512 透明圆角 PNG)
//   - assets/icon.ico                  (多分辨率 Windows ICO: 16/32/48/64/128/256)
//   - ui/logo.png                      (128x128 前端侧栏与 favicon 图标)
//   - go/internal/tray/icon_base.png   (32x32 托盘基础图标，运行时叠加在线绿点/离线灰点)
//   - go/cmd/ladder/rsrc_windows_amd64.syso (零 CGO 内嵌进 ladder.exe 的 Windows PE 图标资源)
//
// 用法：go run scripts/gen_icons.go <src-image-path>
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: go run scripts/gen_icons.go <src-image-path>")
		os.Exit(1)
	}
	srcPath := os.Args[1]
	f, err := os.Open(srcPath)
	if err != nil {
		panic(err)
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		panic(err)
	}

	// 自动检测图标主体边界（跳过外围纯暗底边），保持正方形居中裁剪
	cropped := autoCropSquare(img)
	// 生成 512x512 带平滑抗锯齿圆角透明蒙版的母版
	master := applySquircleMask(resizeBilinear(cropped, 512, 512), 0.22)

	writePNG("assets/logo.png", master)
	writePNG("ui/logo.png", resizeBilinear(master, 128, 128))
	writePNG("go/internal/tray/icon_base.png", resizeBilinear(master, 32, 32))

	sizes := []int{16, 32, 48, 64, 128, 256}
	pngFrames := make([][]byte, len(sizes))
	for i, sz := range sizes {
		var buf bytes.Buffer
		_ = png.Encode(&buf, resizeBilinear(master, sz, sz))
		pngFrames[i] = buf.Bytes()
	}

	icoBytes := buildICO(sizes, pngFrames)
	mustWrite("assets/icon.ico", icoBytes)

	sysoBytes := buildAMD64IconSYSO(sizes, pngFrames)
	mustWrite("go/cmd/ladder/rsrc_windows_amd64.syso", sysoBytes)

	fmt.Printf("Generated icons OK: assets/logo.png, assets/icon.ico (%d B), ui/logo.png, go/internal/tray/icon_base.png, go/cmd/ladder/rsrc_windows_amd64.syso (%d B)\n",
		len(icoBytes), len(sysoBytes))
}

func autoCropSquare(src image.Image) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	// 取四角平均色作为背景参考色
	corners := []color.Color{
		src.At(b.Min.X+2, b.Min.Y+2),
		src.At(b.Max.X-3, b.Min.Y+2),
		src.At(b.Min.X+2, b.Max.Y-3),
		src.At(b.Max.X-3, b.Max.Y-3),
	}
	var br, bg, bb float64
	for _, c := range corners {
		r, g, bl, _ := c.RGBA()
		br += float64(r >> 8)
		bg += float64(g >> 8)
		bb += float64(bl >> 8)
	}
	br /= 4
	bg /= 4
	bb /= 4

	minX, minY, maxX, maxY := w, h, 0, 0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, a := src.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if a>>8 < 20 {
				continue
			}
			dr := float64(r>>8) - br
			dg := float64(g>>8) - bg
			db := float64(bl>>8) - bb
			if math.Sqrt(dr*dr+dg*dg+db*db) > 22 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	// 如果检测到的区域合理（占原图 50%..98%），用其居中正方形，略向内缩 1.5% 去掉边缘抗锯齿灰边
	if maxX > minX && maxY > minY {
		bw := maxX - minX + 1
		bh := maxY - minY + 1
		side := bw
		if bh < side {
			side = bh
		}
		if side >= w/2 && side <= w {
			inset := int(float64(side) * 0.015)
			side -= inset * 2
			cx := (minX + maxX) / 2
			cy := (minY + maxY) / 2
			x0 := cx - side/2
			y0 := cy - side/2
			if x0 < 0 {
				x0 = 0
			}
			if y0 < 0 {
				y0 = 0
			}
			if x0+side > w {
				x0 = w - side
			}
			if y0+side > h {
				y0 = h - side
			}
			out := image.NewNRGBA(image.Rect(0, 0, side, side))
			for y := 0; y < side; y++ {
				for x := 0; x < side; x++ {
					out.Set(x, y, src.At(b.Min.X+x0+x, b.Min.Y+y0+y))
				}
			}
			return out
		}
	}
	// 回退：中心正方形
	side := w
	if h < side {
		side = h
	}
	x0 := (w - side) / 2
	y0 := (h - side) / 2
	out := image.NewNRGBA(image.Rect(0, 0, side, side))
	for y := 0; y < side; y++ {
		for x := 0; x < side; x++ {
			out.Set(x, y, src.At(b.Min.X+x0+x, b.Min.Y+y0+y))
		}
	}
	return out
}

// applySquircleMask 应用平滑抗锯齿圆角矩形蒙版，radiusRatio 为圆角半径占比。
func applySquircleMask(src *image.NRGBA, radiusRatio float64) *image.NRGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	rad := float64(w) * radiusRatio
	halfW := float64(w) / 2.0
	halfH := float64(h) / 2.0
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := src.NRGBAAt(x, y)
			px := math.Abs(float64(x)+0.5-halfW) - (halfW - rad)
			py := math.Abs(float64(y)+0.5-halfH) - (halfH - rad)
			dist := math.Hypot(math.Max(px, 0), math.Max(py, 0)) + math.Min(math.Max(px, py), 0) - rad
			alpha := 1.0
			if dist > 0.75 {
				alpha = 0
			} else if dist > -0.75 {
				alpha = 0.5 - dist/1.5
			}
			c.A = uint8(math.Round(float64(c.A) * alpha))
			out.SetNRGBA(x, y, c)
		}
	}
	return out
}

// resizeBilinear 使用超采样盒滤波缩小（避免图标缩小时锯齿）或双线性缩放。
func resizeBilinear(src image.Image, dstW, dstH int) *image.NRGBA {
	b := src.Bounds()
	srcW, srcH := b.Dx(), b.Dy()
	out := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)
	for dy := 0; dy < dstH; dy++ {
		y0 := float64(dy) * scaleY
		y1 := float64(dy+1) * scaleY
		iy0 := int(math.Floor(y0))
		iy1 := int(math.Ceil(y1))
		if iy1 > srcH {
			iy1 = srcH
		}
		if iy1 <= iy0 {
			iy1 = iy0 + 1
		}
		for dx := 0; dx < dstW; dx++ {
			x0 := float64(dx) * scaleX
			x1 := float64(dx+1) * scaleX
			ix0 := int(math.Floor(x0))
			ix1 := int(math.Ceil(x1))
			if ix1 > srcW {
				ix1 = srcW
			}
			if ix1 <= ix0 {
				ix1 = ix0 + 1
			}
			var sr, sg, sb, sa, wsum float64
			for sy := iy0; sy < iy1; sy++ {
				wy := math.Min(float64(sy+1), y1) - math.Max(float64(sy), y0)
				if wy <= 0 {
					wy = 1
				}
				for sx := ix0; sx < ix1; sx++ {
					wx := math.Min(float64(sx+1), x1) - math.Max(float64(sx), x0)
					if wx <= 0 {
						wx = 1
					}
					w := wx * wy
					r, g, bl, a := src.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
					af := float64(a>>8) / 255.0
					sr += float64(r>>8) * af * w
					sg += float64(g>>8) * af * w
					sb += float64(bl>>8) * af * w
					sa += af * w
					wsum += w
				}
			}
			if wsum <= 0 || sa <= 1e-6 {
				out.SetNRGBA(dx, dy, color.NRGBA{0, 0, 0, 0})
				continue
			}
			out.SetNRGBA(dx, dy, color.NRGBA{
				R: uint8(clamp(math.Round(sr/sa), 0, 255)),
				G: uint8(clamp(math.Round(sg/sa), 0, 255)),
				B: uint8(clamp(math.Round(sb/sa), 0, 255)),
				A: uint8(clamp(math.Round((sa/wsum)*255.0), 0, 255)),
			})
		}
	}
	return out
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func writePNG(path string, img image.Image) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	mustWrite(path, buf.Bytes())
}

func mustWrite(path string, data []byte) {
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		panic(err)
	}
}

// buildICO 组装标准多尺寸 Windows PNG-in-ICO。
func buildICO(sizes []int, frames [][]byte) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))           // reserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))           // type=1 (ICO)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(frames))) // count
	offset := uint32(6 + 16*len(frames))
	for i, sz := range sizes {
		b := byte(sz)
		if sz >= 256 {
			b = 0
		}
		buf.Write([]byte{b, b, 0, 0})
		_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
		_ = binary.Write(&buf, binary.LittleEndian, uint16(32))
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(frames[i])))
		_ = binary.Write(&buf, binary.LittleEndian, offset)
		offset += uint32(len(frames[i]))
	}
	for _, fr := range frames {
		buf.Write(fr)
	}
	return buf.Bytes()
}

// buildAMD64IconSYSO 生成标准 Windows amd64 COFF .rsrc 目标文件，内嵌 RT_ICON(3) 与 RT_GROUP_ICON(14)。
func buildAMD64IconSYSO(sizes []int, frames [][]byte) []byte {
	n := len(frames)
	// 构造 RT_GROUP_ICON (GRPICONDIR + n * GRPICONDIRENTRY)
	var grp bytes.Buffer
	_ = binary.Write(&grp, binary.LittleEndian, uint16(0))
	_ = binary.Write(&grp, binary.LittleEndian, uint16(1))
	_ = binary.Write(&grp, binary.LittleEndian, uint16(n))
	for i, sz := range sizes {
		b := byte(sz)
		if sz >= 256 {
			b = 0
		}
		grp.Write([]byte{b, b, 0, 0})
		_ = binary.Write(&grp, binary.LittleEndian, uint16(1))
		_ = binary.Write(&grp, binary.LittleEndian, uint16(32))
		_ = binary.Write(&grp, binary.LittleEndian, uint32(len(frames[i])))
		_ = binary.Write(&grp, binary.LittleEndian, uint16(i+1)) // icon resource ID = 1..n
	}
	grpBytes := grp.Bytes()

	// 计算 .rsrc 布局：
	// Root Dir (2 entries: type 3 RT_ICON, type 14 RT_GROUP_ICON)
	// Type 3 Dir (n entries: IDs 1..n)
	// Type 14 Dir (1 entry: ID 1)
	// Lang Dirs: n dirs for RT_ICON + 1 dir for RT_GROUP_ICON (each 1 entry: lang 0x0409)
	// Data Entries: n + 1 entries (16 bytes each)
	// Raw payloads (4-byte aligned)
	const dirHdr = 16
	const dirEnt = 8
	const dataEnt = 16

	offRoot := uint32(0)
	offType3 := offRoot + dirHdr + 2*dirEnt
	offType14 := offType3 + dirHdr + uint32(n)*dirEnt
	offLangBase := offType14 + dirHdr + 1*dirEnt
	langDirSize := uint32(dirHdr + 1*dirEnt)
	offDataBase := offLangBase + uint32(n+1)*langDirSize
	offPayload := align4(offDataBase + uint32(n+1)*dataEnt)

	payloads := make([][]byte, n+1)
	copy(payloads, frames)
	payloads[n] = grpBytes

	payloadOffs := make([]uint32, n+1)
	cur := offPayload
	for i, p := range payloads {
		payloadOffs[i] = cur
		cur = align4(cur + uint32(len(p)))
	}
	rsrcSize := cur

	rsrc := make([]byte, rsrcSize)
	writeDir := func(off uint32, entries [][2]uint32) {
		binary.LittleEndian.PutUint16(rsrc[off+14:], uint16(len(entries)))
		for i, e := range entries {
			eo := off + dirHdr + uint32(i)*dirEnt
			binary.LittleEndian.PutUint32(rsrc[eo:], e[0])
			binary.LittleEndian.PutUint32(rsrc[eo+4:], e[1])
		}
	}

	const subDirBit = uint32(0x80000000)
	// Level 1: Root
	writeDir(offRoot, [][2]uint32{
		{3, subDirBit | offType3},   // RT_ICON
		{14, subDirBit | offType14}, // RT_GROUP_ICON
	})
	// Level 2: RT_ICON IDs 1..n
	t3Ent := make([][2]uint32, n)
	for i := 0; i < n; i++ {
		t3Ent[i] = [2]uint32{uint32(i + 1), subDirBit | (offLangBase + uint32(i)*langDirSize)}
	}
	writeDir(offType3, t3Ent)
	// Level 2: RT_GROUP_ICON ID 1
	writeDir(offType14, [][2]uint32{
		{1, subDirBit | (offLangBase + uint32(n)*langDirSize)},
	})
	// Level 3: Lang dirs + Data entries + Relocations
	relocs := make([]uint32, n+1)
	for i := 0; i < n+1; i++ {
		dataOff := offDataBase + uint32(i)*dataEnt
		writeDir(offLangBase+uint32(i)*langDirSize, [][2]uint32{
			{0x0409, dataOff},
		})
		binary.LittleEndian.PutUint32(rsrc[dataOff:], payloadOffs[i])
		binary.LittleEndian.PutUint32(rsrc[dataOff+4:], uint32(len(payloads[i])))
		relocs[i] = dataOff // DataRVA 字段需要 IMAGE_REL_AMD64_ADDR32NB 重定位
		copy(rsrc[payloadOffs[i]:], payloads[i])
	}

	// 组装 COFF Object (IMAGE_FILE_HEADER + 1 Section + rsrc + relocs + 1 symbol + strtab)
	const fileHdrSize = 20
	const secHdrSize = 40
	ptrRaw := uint32(fileHdrSize + secHdrSize)
	ptrReloc := ptrRaw + rsrcSize
	relocSize := uint32(len(relocs) * 10)
	ptrSym := ptrReloc + relocSize

	var out bytes.Buffer
	// IMAGE_FILE_HEADER
	_ = binary.Write(&out, binary.LittleEndian, uint16(0x8664)) // Machine = AMD64
	_ = binary.Write(&out, binary.LittleEndian, uint16(1))      // NumberOfSections
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))      // TimeDateStamp
	_ = binary.Write(&out, binary.LittleEndian, ptrSym)         // PointerToSymbolTable
	_ = binary.Write(&out, binary.LittleEndian, uint32(1))      // NumberOfSymbols
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))      // SizeOfOptionalHeader
	_ = binary.Write(&out, binary.LittleEndian, uint16(0x0104)) // Characteristics

	// IMAGE_SECTION_HEADER (.rsrc)
	var name [8]byte
	copy(name[:], ".rsrc")
	out.Write(name[:])
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))               // VirtualSize
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))               // VirtualAddress
	_ = binary.Write(&out, binary.LittleEndian, rsrcSize)                // SizeOfRawData
	_ = binary.Write(&out, binary.LittleEndian, ptrRaw)                  // PointerToRawData
	_ = binary.Write(&out, binary.LittleEndian, ptrReloc)                // PointerToRelocations
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))               // PointerToLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(relocs)))     // NumberOfRelocations
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))               // NumberOfLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x40000040))      // CNT_INITIALIZED_DATA | MEM_READ

	// Raw .rsrc data
	out.Write(rsrc)

	// Relocations (10 bytes each: VirtualAddress uint32, SymbolTableIndex uint32, Type uint16)
	for _, rva := range relocs {
		_ = binary.Write(&out, binary.LittleEndian, rva)
		_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // symbol 0 = .rsrc
		_ = binary.Write(&out, binary.LittleEndian, uint16(3)) // IMAGE_REL_AMD64_ADDR32NB
	}

	// Symbol table (18 bytes: .rsrc section symbol)
	out.Write(name[:])
	_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // Value
	_ = binary.Write(&out, binary.LittleEndian, int16(1))  // SectionNumber = 1
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // Type
	out.WriteByte(3)                                       // StorageClass = IMAGE_SYM_CLASS_STATIC
	out.WriteByte(0)                                       // NumberOfAuxSymbols

	// String table (empty: uint32(4))
	_ = binary.Write(&out, binary.LittleEndian, uint32(4))

	return out.Bytes()
}

func align4(v uint32) uint32 {
	return (v + 3) &^ 3
}
