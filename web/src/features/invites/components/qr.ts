// A small QR Code encoder (ISO/IEC 18004) for links: byte mode, error
// correction level M, versions 1 to 10, which holds up to 213 bytes.

export type QrMatrix = readonly (readonly boolean[])[];

const MAX_VERSION = 10;
// Per version, for level M: error-correction codewords in each block, and the
// number of blocks.
const ECC_PER_BLOCK = [10, 16, 26, 18, 24, 16, 18, 22, 22, 26] as const;
const BLOCKS = [1, 1, 1, 2, 2, 4, 4, 4, 5, 5] as const;

// Undefined when the text is too long for the largest supported version.
export function encodeQr(text: string): QrMatrix | undefined {
  const bytes = new TextEncoder().encode(text);
  for (let version = 1; version <= MAX_VERSION; version += 1) {
    const headerBits = 4 + (version < 10 ? 8 : 16);
    if (headerBits + bytes.length * 8 <= dataCodewords(version) * 8) {
      return draw(version, withErrorCorrection(version, pack(version, bytes)));
    }
  }
  return undefined;
}

function at(values: ArrayLike<number>, index: number): number {
  return values[index] ?? 0;
}

function sizeOf(version: number): number {
  return version * 4 + 17;
}

// Every module that is not part of a fixed pattern carries data.
function rawCodewords(version: number): number {
  let modules = (16 * version + 128) * version + 64;
  if (version >= 2) {
    const alignments = Math.floor(version / 7) + 2;
    modules -= (25 * alignments - 10) * alignments - 55;
    if (version >= 7) {
      modules -= 36;
    }
  }
  return Math.floor(modules / 8);
}

function dataCodewords(version: number): number {
  return (
    rawCodewords(version) -
    at(ECC_PER_BLOCK, version - 1) * at(BLOCKS, version - 1)
  );
}

// The mode, the length, the bytes, a terminator, and the padding pattern.
function pack(version: number, bytes: Uint8Array): number[] {
  const bits: number[] = [];
  const push = (value: number, length: number): void => {
    for (let bit = length - 1; bit >= 0; bit -= 1) {
      bits.push((value >>> bit) & 1);
    }
  };
  push(0b0100, 4);
  push(bytes.length, version < 10 ? 8 : 16);
  bytes.forEach((byte) => {
    push(byte, 8);
  });
  const capacity = dataCodewords(version) * 8;
  push(0, Math.min(4, capacity - bits.length));
  push(0, (8 - (bits.length % 8)) % 8);
  for (let pad = 0xec; bits.length < capacity; pad ^= 0xec ^ 0x11) {
    push(pad, 8);
  }
  const words: number[] = [];
  for (let index = 0; index < bits.length; index += 8) {
    words.push(parseInt(bits.slice(index, index + 8).join(""), 2));
  }
  return words;
}

// Multiplication in GF(2^8) modulo x^8 + x^4 + x^3 + x^2 + 1.
function multiply(x: number, y: number): number {
  let product = 0;
  for (let bit = 7; bit >= 0; bit -= 1) {
    product = (product << 1) ^ ((product >>> 7) * 0x11d);
    product ^= ((y >>> bit) & 1) * x;
  }
  return product;
}

function generator(degree: number): number[] {
  const result = Array.from({ length: degree }, (_, i): number =>
    i === degree - 1 ? 1 : 0,
  );
  let root = 1;
  for (let step = 0; step < degree; step += 1) {
    for (let index = 0; index < degree; index += 1) {
      result[index] = multiply(at(result, index), root) ^ at(result, index + 1);
    }
    root = multiply(root, 2);
  }
  return result;
}

function remainder(data: readonly number[], divisor: number[]): number[] {
  const result = divisor.map(() => 0);
  for (const word of data) {
    const factor = word ^ (result.shift() ?? 0);
    result.push(0);
    divisor.forEach((coefficient, index) => {
      result[index] = at(result, index) ^ multiply(coefficient, factor);
    });
  }
  return result;
}

// Splits the data into blocks, adds each block's correction, and interleaves.
function withErrorCorrection(version: number, data: number[]): number[] {
  const blocks = at(BLOCKS, version - 1);
  const eccLength = at(ECC_PER_BLOCK, version - 1);
  const raw = rawCodewords(version);
  const shortBlocks = blocks - (raw % blocks);
  const shortData = Math.floor(raw / blocks) - eccLength;
  const divisor = generator(eccLength);
  const parts: { data: number[]; ecc: number[] }[] = [];
  let offset = 0;
  for (let block = 0; block < blocks; block += 1) {
    const length = shortData + (block < shortBlocks ? 0 : 1);
    const part = data.slice(offset, offset + length);
    offset += length;
    parts.push({ data: part, ecc: remainder(part, divisor) });
  }
  const result: number[] = [];
  for (let index = 0; index <= shortData; index += 1) {
    for (const part of parts) {
      if (index < part.data.length) {
        result.push(at(part.data, index));
      }
    }
  }
  for (let index = 0; index < eccLength; index += 1) {
    for (const part of parts) {
      result.push(at(part.ecc, index));
    }
  }
  return result;
}

class Canvas {
  readonly size: number;
  readonly dark: boolean[][];
  readonly fixed: boolean[][];

  constructor(size: number) {
    this.size = size;
    this.dark = blank(size);
    this.fixed = blank(size);
  }

  get(x: number, y: number): boolean {
    return this.dark[y]?.[x] ?? false;
  }

  isFixed(x: number, y: number): boolean {
    return this.fixed[y]?.[x] ?? true;
  }

  put(x: number, y: number, dark: boolean): void {
    const row = this.dark[y];
    if (row !== undefined && x >= 0 && x < this.size) {
      row[x] = dark;
    }
  }

  fix(x: number, y: number, dark: boolean): void {
    this.put(x, y, dark);
    const row = this.fixed[y];
    if (row !== undefined && x >= 0 && x < this.size) {
      row[x] = true;
    }
  }
}

function blank(size: number): boolean[][] {
  return Array.from({ length: size }, () =>
    Array.from({ length: size }, () => false),
  );
}

function draw(version: number, codewords: number[]): QrMatrix {
  const canvas = new Canvas(sizeOf(version));
  drawFixedPatterns(canvas, version);
  drawFormat(canvas, 0);
  drawCodewords(canvas, codewords);
  let best = 0;
  let lowest = Number.POSITIVE_INFINITY;
  for (let mask = 0; mask < 8; mask += 1) {
    applyMask(canvas, mask);
    drawFormat(canvas, mask);
    const score = penalty(canvas);
    if (score < lowest) {
      best = mask;
      lowest = score;
    }
    applyMask(canvas, mask);
  }
  applyMask(canvas, best);
  drawFormat(canvas, best);
  return canvas.dark;
}

function alignmentPositions(version: number): number[] {
  if (version === 1) {
    return [];
  }
  const count = Math.floor(version / 7) + 2;
  const step = Math.ceil((version * 4 + 4) / (count * 2 - 2)) * 2;
  const positions = [6];
  for (let index = count - 2; index >= 0; index -= 1) {
    positions.push(sizeOf(version) - 7 - index * step);
  }
  return positions;
}

// A square pattern whose rings are dark except at the given distances.
function drawRings(
  canvas: Canvas,
  centreX: number,
  centreY: number,
  radius: number,
  light: readonly number[],
): void {
  for (let dy = -radius; dy <= radius; dy += 1) {
    for (let dx = -radius; dx <= radius; dx += 1) {
      const ring = Math.max(Math.abs(dx), Math.abs(dy));
      canvas.fix(centreX + dx, centreY + dy, !light.includes(ring));
    }
  }
}

function drawFixedPatterns(canvas: Canvas, version: number): void {
  const { size } = canvas;
  for (let index = 0; index < size; index += 1) {
    canvas.fix(6, index, index % 2 === 0);
    canvas.fix(index, 6, index % 2 === 0);
  }
  for (const [x, y] of [
    [3, 3],
    [size - 4, 3],
    [3, size - 4],
  ] as const) {
    drawRings(canvas, x, y, 4, [2, 4]);
  }
  const positions = alignmentPositions(version);
  const last = positions.length - 1;
  positions.forEach((x, i) => {
    positions.forEach((y, j) => {
      const onFinder =
        (i === 0 && j === 0) ||
        (i === 0 && j === last) ||
        (i === last && j === 0);
      if (!onFinder) {
        drawRings(canvas, x, y, 2, [1]);
      }
    });
  });
  if (version >= 7) {
    drawVersion(canvas, version);
  }
}

function drawVersion(canvas: Canvas, version: number): void {
  let rest = version;
  for (let step = 0; step < 12; step += 1) {
    rest = (rest << 1) ^ ((rest >>> 11) * 0x1f25);
  }
  const bits = (version << 12) | rest;
  for (let index = 0; index < 18; index += 1) {
    const dark = ((bits >>> index) & 1) === 1;
    const far = canvas.size - 11 + (index % 3);
    const near = Math.floor(index / 3);
    canvas.fix(far, near, dark);
    canvas.fix(near, far, dark);
  }
}

// Level M has the format bits 00, so the data is the mask alone.
function drawFormat(canvas: Canvas, mask: number): void {
  let rest = mask;
  for (let step = 0; step < 10; step += 1) {
    rest = (rest << 1) ^ ((rest >>> 9) * 0x537);
  }
  const bits = ((mask << 10) | rest) ^ 0x5412;
  const dark = (index: number): boolean => ((bits >>> index) & 1) === 1;
  const { size } = canvas;
  for (let index = 0; index <= 5; index += 1) {
    canvas.fix(8, index, dark(index));
  }
  canvas.fix(8, 7, dark(6));
  canvas.fix(8, 8, dark(7));
  canvas.fix(7, 8, dark(8));
  for (let index = 9; index < 15; index += 1) {
    canvas.fix(14 - index, 8, dark(index));
  }
  for (let index = 0; index < 8; index += 1) {
    canvas.fix(size - 1 - index, 8, dark(index));
  }
  for (let index = 8; index < 15; index += 1) {
    canvas.fix(8, size - 15 + index, dark(index));
  }
  canvas.fix(8, size - 8, true);
}

// Two-module columns from the right edge, alternating up and down, skipping
// the vertical timing column.
function drawCodewords(canvas: Canvas, codewords: number[]): void {
  const { size } = canvas;
  let bit = 0;
  for (let right = size - 1; right >= 1; right -= 2) {
    if (right === 6) {
      right = 5;
    }
    const upward = ((right + 1) & 2) === 0;
    for (let vertical = 0; vertical < size; vertical += 1) {
      const y = upward ? size - 1 - vertical : vertical;
      for (const x of [right, right - 1]) {
        if (!canvas.isFixed(x, y) && bit < codewords.length * 8) {
          const word = at(codewords, bit >>> 3);
          canvas.put(x, y, ((word >>> (7 - (bit & 7))) & 1) === 1);
          bit += 1;
        }
      }
    }
  }
}

const MASKS: readonly ((x: number, y: number) => boolean)[] = [
  (x, y) => (x + y) % 2 === 0,
  (_, y) => y % 2 === 0,
  (x) => x % 3 === 0,
  (x, y) => (x + y) % 3 === 0,
  (x, y) => (Math.floor(x / 3) + Math.floor(y / 2)) % 2 === 0,
  (x, y) => ((x * y) % 2) + ((x * y) % 3) === 0,
  (x, y) => (((x * y) % 2) + ((x * y) % 3)) % 2 === 0,
  (x, y) => (((x + y) % 2) + ((x * y) % 3)) % 2 === 0,
];

// Applying a mask twice restores the canvas.
function applyMask(canvas: Canvas, mask: number): void {
  for (let y = 0; y < canvas.size; y += 1) {
    for (let x = 0; x < canvas.size; x += 1) {
      if (!canvas.isFixed(x, y) && MASKS[mask]?.(x, y) === true) {
        canvas.put(x, y, !canvas.get(x, y));
      }
    }
  }
}

const FINDER_LIKE = /(?=10111010000|00001011101)/gu;

// The standard's four penalties; the mask with the lowest sum reads best.
function penalty(canvas: Canvas): number {
  const { size } = canvas;
  const span = Array.from({ length: size }, (_, index) => index);
  const lines = span.flatMap((a) => [
    span.map((b) => (canvas.get(b, a) ? "1" : "0")).join(""),
    span.map((b) => (canvas.get(a, b) ? "1" : "0")).join(""),
  ]);
  let score = 0;
  for (const line of lines) {
    for (const run of line.match(/0{5,}|1{5,}/gu) ?? []) {
      score += run.length - 2;
    }
    score += [...line.matchAll(FINDER_LIKE)].length * 40;
  }
  let dark = 0;
  for (const y of span) {
    for (const x of span) {
      const colour = canvas.get(x, y);
      dark += colour ? 1 : 0;
      if (
        x + 1 < size &&
        y + 1 < size &&
        colour === canvas.get(x + 1, y) &&
        colour === canvas.get(x, y + 1) &&
        colour === canvas.get(x + 1, y + 1)
      ) {
        score += 3;
      }
    }
  }
  const total = size * size;
  return score + Math.floor(Math.abs(dark * 20 - total * 10) / total) * 10;
}
