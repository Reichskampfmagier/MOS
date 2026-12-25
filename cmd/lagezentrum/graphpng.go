package main

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"hash/adler32"
	"hash/crc32"
	"image/color"
	"sync"
)

// Кадр графа большой, и сжатие занимало больше времени, чем рисование. Обычный
// image/png сжимает одним ядром, здесь — полосами на всех: каждая полоса сжимается сама
// по себе, а вместе они — один обычный поток zlib.

// squeezers — готовые к работе сжиматели: каждый новый — мегабайт памяти.
var squeezers = sync.Pool{New: func() any {
	w, _ := flate.NewWriter(nil, flate.BestSpeed)
	return w
}}

// png — картинка в PNG: краска пикселя — номер цвета в pal, нулевой — прозрачный.
func (k *ink) png(pal [256]color.RGBA) []byte {
	parts := make([]bytes.Buffer, graphBand)
	var sum uint32
	var wg sync.WaitGroup
	wg.Go(func() { // общая сумма считается подряд
		h := adler32.New()
		for y := range k.h {
			h.Write([]byte{0})
			h.Write(k.pix[y*k.w : (y+1)*k.w])
		}
		sum = h.Sum32()
	})
	inParallel(graphBand, 1, func(from, to int) {
		w := squeezers.Get().(*flate.Writer)
		defer squeezers.Put(w)
		for i := from; i < to; i++ {
			w.Reset(&parts[i])
			for y := k.h * i / graphBand; y < k.h*(i+1)/graphBand; y++ {
				w.Write([]byte{0}) // строка — как есть, без предсказания
				w.Write(k.pix[y*k.w : (y+1)*k.w])
			}
			if i < graphBand-1 {
				w.Flush() // конец полосы, но не потока
			} else {
				w.Close()
			}
		}
	})
	wg.Wait()

	size := 1024
	for i := range parts {
		size += parts[i].Len() + 12
	}
	out := append(make([]byte, 0, size), "\x89PNG\r\n\x1a\n"...)
	chunk := func(name string, data ...[]byte) {
		n := 0
		for _, d := range data {
			n += len(d)
		}
		out = binary.BigEndian.AppendUint32(out, uint32(n))
		at := len(out)
		out = append(out, name...)
		for _, d := range data {
			out = append(out, d...)
		}
		out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(out[at:]))
	}
	head := binary.BigEndian.AppendUint32(nil, uint32(k.w))
	head = binary.BigEndian.AppendUint32(head, uint32(k.h))
	chunk("IHDR", append(head, 8, 3, 0, 0, 0)) // 8 бит на пиксель, цвета из таблицы
	var table []byte
	for _, c := range pal {
		table = append(table, c.R, c.G, c.B)
	}
	chunk("PLTE", table)
	chunk("tRNS", []byte{0})
	chunk("IDAT", []byte{0x78, 0x01}) // заголовок zlib
	for i := range parts {
		chunk("IDAT", parts[i].Bytes())
	}
	chunk("IDAT", binary.BigEndian.AppendUint32(nil, sum))
	chunk("IEND")
	return out
}
