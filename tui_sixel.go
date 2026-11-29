package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func decodeImageViaSips(ctx context.Context, b []byte) (image.Image, string, error) {
	sipsPath, err := exec.LookPath("/usr/bin/sips")
	if err != nil {
		return nil, "", fmt.Errorf("sips unavailable: %v", err)
	} else {
		tmpDir, dirErr := os.MkdirTemp("", "datatree-sips-*")
		if dirErr != nil {
			return nil, "", fmt.Errorf("cannot create temp dir for sips: %v", dirErr)
		} else {
			defer os.RemoveAll(tmpDir)
			inPath := filepath.Join(tmpDir, "input.img")
			outPath := filepath.Join(tmpDir, "output.png")
			if writeErr := os.WriteFile(inPath, b, 0600); writeErr != nil {
				return nil, "", fmt.Errorf("cannot write temp image: %v", writeErr)
			} else {
				sipsCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
				defer cancel()
				cmd := exec.CommandContext(sipsCtx, sipsPath, "-s", "format", "png", inPath, "--out", outPath)
				if runErr := cmd.Run(); runErr != nil {
					return nil, "", fmt.Errorf("sips conversion failed: %v", runErr)
				} else {
					pngBytes, readErr := os.ReadFile(outPath)
					if readErr != nil {
						return nil, "", fmt.Errorf("cannot read converted png: %v", readErr)
					} else {
						img, decErr := png.Decode(bytes.NewReader(pngBytes))
						if decErr != nil {
							return nil, "", fmt.Errorf("cannot decode sips png: %v", decErr)
						} else {
							return img, "png", nil
						}
					}
				}
			}
		}
	}
}

func decodeImageBytesWithContext(ctx context.Context, b []byte) (image.Image, string, error) {
	if ctx.Err() != nil {
		return nil, "", ctx.Err()
	} else {
		img, format, err := image.Decode(bytes.NewReader(b))
		if err == nil {
			return img, format, nil
		} else {
			sipsImg, sipsFmt, sipsErr := decodeImageViaSips(ctx, b)
			if sipsErr == nil {
				return sipsImg, sipsFmt, nil
			} else {
				return nil, "", fmt.Errorf("cannot decode image: %v", err)
			}
		}
	}
}

func decodeImageBytes(b []byte) (image.Image, string, error) {
	return decodeImageBytesWithContext(context.Background(), b)
}

func blendOverDarkBG(c color.Color) color.RGBA {
	r16, g16, b16, a16 := c.RGBA()
	if a16 == 0xffff {
		return color.RGBA{R: uint8(r16 >> 8), G: uint8(g16 >> 8), B: uint8(b16 >> 8), A: 255}
	} else {
		// Alpha-blend premultiplied color over dark slate background (24, 24, 28)
		invA := uint32(0xffff - a16)
		r := (r16 + (24*invA)/255) >> 8
		g := (g16 + (24*invA)/255) >> 8
		b := (b16 + (28*invA)/255) >> 8
		return color.RGBA{R: uint8(r), G: uint8(g), B: uint8(b), A: 255}
	}
}

func resizeImageNearest(src image.Image, targetWidth int, targetHeight int) image.Image {
	if targetWidth <= 0 {
		targetWidth = 1
	} else {
		// valid target width
	}
	if targetHeight <= 0 {
		targetHeight = 1
	} else {
		// valid target height
	}
	srcBounds := src.Bounds()
	srcWidth := srcBounds.Dx()
	srcHeight := srcBounds.Dy()
	if srcWidth <= 0 || srcHeight <= 0 {
		return src
	} else {
		dst := image.NewRGBA(image.Rect(0, 0, targetWidth, targetHeight))
		for y := 0; y < targetHeight; y++ {
			y0 := srcBounds.Min.Y + (y * srcHeight / targetHeight)
			y1 := srcBounds.Min.Y + ((y + 1) * srcHeight / targetHeight)
			if y1 <= y0 {
				y1 = y0 + 1
			} else {
				// valid y span
			}
			yStep := (y1 - y0) / 4
			if yStep < 1 {
				yStep = 1
			} else {
				// bounded sample step
			}
			for x := 0; x < targetWidth; x++ {
				x0 := srcBounds.Min.X + (x * srcWidth / targetWidth)
				x1 := srcBounds.Min.X + ((x + 1) * srcWidth / targetWidth)
				if x1 <= x0 {
					x1 = x0 + 1
				} else {
					// valid x span
				}
				xStep := (x1 - x0) / 4
				if xStep < 1 {
					xStep = 1
				} else {
					// bounded sample step
				}
				var rSum, gSum, bSum, count uint32
				for sy := y0; sy < y1; sy += yStep {
					for sx := x0; sx < x1; sx += xStep {
						px := blendOverDarkBG(src.At(sx, sy))
						rSum += uint32(px.R)
						gSum += uint32(px.G)
						bSum += uint32(px.B)
						count++
					}
				}
				if count == 0 {
					dst.Set(x, y, blendOverDarkBG(src.At(x0, y0)))
				} else {
					dst.Set(x, y, color.RGBA{R: uint8(rSum / count), G: uint8(gSum / count), B: uint8(bSum / count), A: 255})
				}
			}
		}
		return dst
	}
}

func fitDimensions(srcW int, srcH int, maxW int, maxH int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return maxW, maxH
	} else if maxW <= 0 || maxH <= 0 {
		return 1, 1
	} else {
		targetW := maxW
		targetH := (srcH * maxW) / srcW
		if targetH > maxH {
			targetH = maxH
			targetW = (srcW * maxH) / srcH
		} else {
			// aspect ratio fits within maxH
		}
		if targetW < 1 {
			targetW = 1
		} else {
			// keep targetW
		}
		if targetH < 1 {
			targetH = 1
		} else {
			// keep targetH
		}
		return targetW, targetH
	}
}

func renderImageHalfBlock(img image.Image, maxCols int, maxRows int) string {
	b := img.Bounds()
	targetW, targetH := fitDimensions(b.Dx(), b.Dy(), maxCols, maxRows*2)
	resized := resizeImageNearest(img, targetW, targetH)

	var sb strings.Builder
	for y := 0; y < targetH; y += 2 {
		for x := 0; x < targetW; x++ {
			cTop := color.RGBAModel.Convert(resized.At(x, y)).(color.RGBA)
			if y+1 < targetH {
				cBot := color.RGBAModel.Convert(resized.At(x, y+1)).(color.RGBA)
				sb.WriteString(fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀", cTop.R, cTop.G, cTop.B, cBot.R, cBot.G, cBot.B))
			} else {
				sb.WriteString(fmt.Sprintf("\x1b[38;2;%d;%d;%dm\x1b[49m▀", cTop.R, cTop.G, cTop.B))
			}
		}
		sb.WriteString("\x1b[0m\n")
	}
	return sb.String()
}

func renderImageASCII(img image.Image, maxCols int, maxRows int) string {
	ramp := " .:-=+*#%@"
	rampLen := len(ramp)
	b := img.Bounds()
	targetW, targetH := fitDimensions(b.Dx(), b.Dy(), maxCols, maxRows)
	resized := resizeImageNearest(img, targetW, targetH)

	var sb strings.Builder
	for y := 0; y < targetH; y++ {
		for x := 0; x < targetW; x++ {
			c := color.RGBAModel.Convert(resized.At(x, y)).(color.RGBA)
			lum := (int(c.R)*299 + int(c.G)*587 + int(c.B)*114) / 1000
			charIdx := lum * (rampLen - 1) / 255
			sb.WriteByte(ramp[charIdx])
		}
		sb.WriteByte('\n')
	}
	return sb.String()
}

func renderImageSixel(img image.Image, maxCols int, maxRows int) (string, error) {
	b := img.Bounds()
	// In terminals, 1 character cell is approximately 8x16 pixels.
	pixelW := maxCols * 8
	pixelH := maxRows * 16
	targetW, targetH := fitDimensions(b.Dx(), b.Dy(), pixelW, pixelH)
	resized := resizeImageNearest(img, targetW, targetH)

	// Collect unique quantized colors (palette of up to 64 colors)
	palette := make([]color.RGBA, 0, 64)
	colorMap := make(map[uint32]int)

	getPaletteIndex := func(c color.RGBA) int {
		// Quantize to 5 bits per channel (32 levels)
		qr := (c.R >> 3) & 0x1f
		qg := (c.G >> 3) & 0x1f
		qb := (c.B >> 3) & 0x1f
		key := (uint32(qr) << 10) | (uint32(qg) << 5) | uint32(qb)
		if idx, ok := colorMap[key]; ok {
			return idx
		} else {
			if len(palette) < 64 {
				idx = len(palette)
				palette = append(palette, c)
				colorMap[key] = idx
				return idx
			} else {
				// Find closest existing color in palette
				bestIdx := 0
				bestDist := 100000000
				for i, palColor := range palette {
					dr := int(c.R) - int(palColor.R)
					dg := int(c.G) - int(palColor.G)
					db := int(c.B) - int(palColor.B)
					dist := dr*dr + dg*dg + db*db
					if dist < bestDist {
						bestDist = dist
						bestIdx = i
					} else {
						// keep looking
					}
				}
				colorMap[key] = bestIdx
				return bestIdx
			}
		}
	}

	// First pass: build palette and precompute palette index grid once
	palGrid := make([]int, targetW*targetH)
	for y := 0; y < targetH; y++ {
		for x := 0; x < targetW; x++ {
			c := color.RGBAModel.Convert(resized.At(x, y)).(color.RGBA)
			palGrid[y*targetW+x] = getPaletteIndex(c)
		}
	}

	var sb strings.Builder
	// Sixel intro: DCS q (Device Control String)
	sb.WriteString("\x1bPq\"1;1")
	sb.WriteString(fmt.Sprintf(";%d;%d", targetW, targetH))

	// Define palette registers: #<id>;2;<r-pct>;<g-pct>;<b-pct>
	for i, palColor := range palette {
		rPct := int(palColor.R) * 100 / 255
		gPct := int(palColor.G) * 100 / 255
		bPct := int(palColor.B) * 100 / 255
		sb.WriteString(fmt.Sprintf("#%d;2;%d;%d;%d", i, rPct, gPct, bPct))
	}

	// Render sixel bands of 6 vertical pixels each using precomputed palGrid
	for y := 0; y < targetH; y += 6 {
		for palIdx := range palette {
			activeSixel := false
			var band strings.Builder
			for x := 0; x < targetW; x++ {
				var sixelByte byte
				for bit := 0; bit < 6; bit++ {
					py := y + bit
					if py < targetH {
						if palGrid[py*targetW+x] == palIdx {
							sixelByte |= 1 << bit
						} else {
							// different color
						}
					} else {
						// past image height
					}
				}
				if sixelByte != 0 {
					activeSixel = true
				} else {
					// zero pixel
				}
				band.WriteByte(63 + sixelByte)
			}
			if activeSixel {
				sb.WriteString(fmt.Sprintf("#%d", palIdx))
				sb.WriteString(band.String())
				sb.WriteByte('$') // carriage return
			} else {
				// skip empty color band
			}
		}
		sb.WriteByte('-') // next sixel line
	}

	// Sixel end: ST (\x1b\)
	sb.WriteString("\x1b\\")
	return sb.String(), nil
}
