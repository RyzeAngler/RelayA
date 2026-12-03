import { execFileSync } from "node:child_process";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { deflateSync } from "node:zlib";

const root = resolve(import.meta.dirname, "..");
const sourceJpg = join(
  root,
  "docs",
  "assets",
  "designs",
  "2026-12-02-suxuan-rebrand-and-adapter-plugins",
  "suxian_v2_3_ink_celadon_wave_1796214750643.jpg",
);
const desktopIconsDir = join(root, "desktop", "resources", "icons");
const frontendPublicDir = join(root, "src", "frontend", "public");

function crc32(buffer) {
  let crc = 0xffffffff;
  for (let i = 0; i < buffer.length; i++) {
    crc ^= buffer[i];
    for (let b = 0; b < 8; b++) {
      crc = (crc >>> 1) ^ (0xedb88320 & -(crc & 1));
    }
  }
  return (crc ^ 0xffffffff) >>> 0;
}

function pngChunk(type, data) {
  const typeBytes = Buffer.from(type, "ascii");
  const length = Buffer.alloc(4);
  length.writeUInt32BE(data.length, 0);
  const crcBuf = Buffer.alloc(4);
  crcBuf.writeUInt32BE(crc32(Buffer.concat([typeBytes, data])), 0);
  return Buffer.concat([length, typeBytes, data, crcBuf]);
}

function encodePng(width, height, rgba) {
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 6; // RGBA
  ihdr[10] = 0;
  ihdr[11] = 0;
  ihdr[12] = 0;
  const stride = width * 4;
  const raw = Buffer.alloc((stride + 1) * height);
  for (let y = 0; y < height; y++) {
    raw[y * (stride + 1)] = 0;
    rgba.copy(raw, y * (stride + 1) + 1, y * stride, (y + 1) * stride);
  }
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    pngChunk("IHDR", ihdr),
    pngChunk("IDAT", deflateSync(raw, { level: 9 })),
    pngChunk("IEND", Buffer.alloc(0)),
  ]);
}

function decodeBmp(buffer) {
  if (buffer.toString("ascii", 0, 2) !== "BM") {
    throw new Error("Expected BMP input");
  }
  const pixelOffset = buffer.readUInt32LE(10);
  const width = buffer.readInt32LE(18);
  const rawHeight = buffer.readInt32LE(22);
  const height = Math.abs(rawHeight);
  const topDown = rawHeight < 0;
  const bpp = buffer.readUInt16LE(28);
  if (bpp !== 24 && bpp !== 32) {
    throw new Error(`Unsupported BMP depth: ${bpp}`);
  }
  const bytesPerPixel = bpp / 8;
  const rowStride = Math.ceil((width * bytesPerPixel) / 4) * 4;
  const rgba = Buffer.alloc(width * height * 4);
  for (let y = 0; y < height; y++) {
    const srcY = topDown ? y : height - 1 - y;
    const rowStart = pixelOffset + srcY * rowStride;
    for (let x = 0; x < width; x++) {
      const src = rowStart + x * bytesPerPixel;
      const dst = (y * width + x) * 4;
      rgba[dst] = buffer[src + 2];
      rgba[dst + 1] = buffer[src + 1];
      rgba[dst + 2] = buffer[src];
      rgba[dst + 3] = 255;
    }
  }
  return { width, height, rgba };
}

function detectGlyphAndSurface({ width, height, rgba }) {
  // Sample clean warm porcelain surface from the interior of the tile (upper-left away from glyph & bevel).
  let sr = 0;
  let sg = 0;
  let sb = 0;
  let sc = 0;
  for (let y = 250; y <= 285; y++) {
    for (let x = 265; x <= 305; x++) {
      const i = (y * width + x) * 4;
      sr += rgba[i];
      sg += rgba[i + 1];
      sb += rgba[i + 2];
      sc++;
    }
  }
  const bg = [sr / sc, sg / sc, sb / sc];

  // Locate the exact bounding box of ONLY the ink S + celadon dot inside the clean interior (away from tile corners).
  let minX = width;
  let maxX = 0;
  let minY = height;
  let maxY = 0;
  for (let y = 285; y <= 725; y++) {
    for (let x = 310; x <= 735; x++) {
      const i = (y * width + x) * 4;
      const dr = Math.abs(rgba[i] - bg[0]);
      const dg = Math.abs(rgba[i + 1] - bg[1]);
      const db = Math.abs(rgba[i + 2] - bg[2]);
      if (dr + dg + db > 55) {
        if (x < minX) minX = x;
        if (x > maxX) maxX = x;
        if (y < minY) minY = y;
        if (y > maxY) maxY = y;
      }
    }
  }
  const gw = maxX - minX + 1;
  const gh = maxY - minY + 1;
  // Balanced optical scale: glyph occupies ~64% of the squircle tile with generous porcelain breathing room.
  const span = Math.round(Math.max(gw, gh) * 1.56);
  const cx = (minX + maxX) / 2;
  const cy = (minY + maxY) / 2;
  return {
    bg,
    glyph: { minX, maxX, minY, maxY, gw, gh },
    x0: cx - span / 2,
    y0: cy - span / 2,
    size: span,
    safeClip: {
      minX: minX - 20,
      maxX: maxX + 20,
      minY: minY - 20,
      maxY: maxY + 20,
    },
  };
}

function sampleGlyphSafe(src, bounds, sx, sy) {
  const { safeClip, bg } = bounds;
  if (
    sx < safeClip.minX ||
    sx > safeClip.maxX ||
    sy < safeClip.minY ||
    sy > safeClip.maxY
  ) {
    return bg;
  }
  const [r, g, b] = sampleBilinear(src, sx, sy);
  // Smoothly key out subtle JPEG / lighting variation of the porcelain backdrop while preserving crisp anti-aliased ink & celadon edges.
  const diff = Math.abs(r - bg[0]) + Math.abs(g - bg[1]) + Math.abs(b - bg[2]);
  if (diff <= 34) return bg;
  if (diff < 60) {
    const t = (diff - 34) / (60 - 34);
    const s = t * t * (3 - 2 * t);
    return [
      bg[0] * (1 - s) + r * s,
      bg[1] * (1 - s) + g * s,
      bg[2] * (1 - s) + b * s,
    ];
  }
  return [r, g, b];
}

function sampleBilinear(src, sx, sy) {
  const x = Math.max(0, Math.min(src.width - 1.001, sx));
  const y = Math.max(0, Math.min(src.height - 1.001, sy));
  const x0 = Math.floor(x);
  const y0 = Math.floor(y);
  const x1 = x0 + 1;
  const y1 = y0 + 1;
  const fx = x - x0;
  const fy = y - y0;
  const idx = (px, py) => (py * src.width + px) * 4;
  const i00 = idx(x0, y0);
  const i10 = idx(x1, y0);
  const i01 = idx(x0, y1);
  const i11 = idx(x1, y1);
  const out = [0, 0, 0];
  for (let c = 0; c < 3; c++) {
    const top = src.rgba[i00 + c] * (1 - fx) + src.rgba[i10 + c] * fx;
    const bot = src.rgba[i01 + c] * (1 - fx) + src.rgba[i11 + c] * fx;
    out[c] = top * (1 - fy) + bot * fy;
  }
  return out;
}

function renderSquircleIcon(src, bounds, outputSize, marginRatio) {
  const rgba = Buffer.alloc(outputSize * outputSize * 4);
  const tileSize = outputSize * (1 - marginRatio * 2);
  const halfTile = tileSize / 2;
  const center = outputSize / 2;
  const power = 4.6; // Apple macOS continuous squircle approximation
  const samples = 4; // 4x4 supersampling for crisp anti-aliased edges

  for (let y = 0; y < outputSize; y++) {
    for (let x = 0; x < outputSize; x++) {
      let cov = 0;
      let rAcc = 0;
      let gAcc = 0;
      let bAcc = 0;
      for (let sy = 0; sy < samples; sy++) {
        for (let sx = 0; sx < samples; sx++) {
          const px = x + (sx + 0.5) / samples;
          const py = y + (sy + 0.5) / samples;
          const nx = Math.abs((px - center) / halfTile);
          const ny = Math.abs((py - center) / halfTile);
          const dist = Math.pow(nx, power) + Math.pow(ny, power);
          if (dist <= 1) {
            cov++;
            const u = (px - (center - halfTile)) / tileSize;
            const v = (py - (center - halfTile)) / tileSize;
            const [r, g, b] = sampleGlyphSafe(
              src,
              bounds,
              bounds.x0 + u * bounds.size,
              bounds.y0 + v * bounds.size,
            );
            // Subtle architectural rim & top-to-bottom porcelain warmth gradient.
            const shade = 1 - v * 0.025;
            const rim = dist > 0.968 ? 0.945 : 1;
            rAcc += r * shade * rim;
            gAcc += g * shade * rim;
            bAcc += b * shade * rim;
          }
        }
      }
      const dst = (y * outputSize + x) * 4;
      if (cov > 0) {
        rgba[dst] = Math.round(rAcc / cov);
        rgba[dst + 1] = Math.round(gAcc / cov);
        rgba[dst + 2] = Math.round(bAcc / cov);
        rgba[dst + 3] = Math.round((cov / (samples * samples)) * 255);
      }
    }
  }
  return encodePng(outputSize, outputSize, rgba);
}

function encodeIco(entries) {
  const header = Buffer.alloc(6);
  header.writeUInt16LE(0, 0);
  header.writeUInt16LE(1, 2); // ICO
  header.writeUInt16LE(entries.length, 4);
  const dir = Buffer.alloc(16 * entries.length);
  let offset = header.length + dir.length;
  for (let i = 0; i < entries.length; i++) {
    const { size, png } = entries[i];
    const base = i * 16;
    dir[base] = size >= 256 ? 0 : size;
    dir[base + 1] = size >= 256 ? 0 : size;
    dir[base + 2] = 0;
    dir[base + 3] = 0;
    dir.writeUInt16LE(1, base + 4);
    dir.writeUInt16LE(32, base + 6);
    dir.writeUInt32LE(png.length, base + 8);
    dir.writeUInt32LE(offset, base + 12);
    offset += png.length;
  }
  return Buffer.concat([header, dir, ...entries.map((entry) => entry.png)]);
}

function encodeIcns(entries) {
  const chunks = entries.map(({ type, png }) => {
    const chunkHeader = Buffer.alloc(8);
    chunkHeader.write(type, 0, 4, "ascii");
    chunkHeader.writeUInt32BE(png.length + 8, 4);
    return Buffer.concat([chunkHeader, png]);
  });
  const totalSize = 8 + chunks.reduce((sum, buf) => sum + buf.length, 0);
  const header = Buffer.alloc(8);
  header.write("icns", 0, 4, "ascii");
  header.writeUInt32BE(totalSize, 4);
  return Buffer.concat([header, ...chunks]);
}

function buildIcons() {
  mkdirSync(desktopIconsDir, { recursive: true });
  mkdirSync(frontendPublicDir, { recursive: true });
  const tempDir = mkdtempSync(join(tmpdir(), "suxuan-icons-"));
  try {
    const bmpPath = join(tempDir, "source.bmp");
    execFileSync("sips", ["-s", "format", "bmp", sourceJpg, "--out", bmpPath], {
      stdio: "ignore",
    });
    const decoded = decodeBmp(readFileSync(bmpPath));
    const bounds = detectGlyphAndSurface(decoded);
    console.log("Detected glyph & surface:", bounds);

    // 1. macOS / Electron master icon (1024x1024 with Apple HIG ~9.7% safe margin -> ~824x824 squircle).
    const masterPng = renderSquircleIcon(decoded, bounds, 1024, 0.097);
    writeFileSync(join(desktopIconsDir, "icon.png"), masterPng);

    // 2. Web favicon & sidebar emblem (256x256 full-bleed transparent squircle, 2% margin for crisp small rendering).
    const webBadgePng = renderSquircleIcon(decoded, bounds, 256, 0.02);
    writeFileSync(join(frontendPublicDir, "suxuan-icon.png"), webBadgePng);

    // 3. macOS .icns (modern PNG-backed OSType chunks: 16..1024 + Retina @2x).
    const macPngs = new Map();
    for (const size of [16, 32, 64, 128, 256, 512, 1024]) {
      macPngs.set(
        size,
        size === 1024
          ? masterPng
          : renderSquircleIcon(decoded, bounds, size, 0.097),
      );
    }
    const icnsEntries = [
      { type: "icp4", png: macPngs.get(16) },
      { type: "icp5", png: macPngs.get(32) },
      { type: "icp6", png: macPngs.get(64) },
      { type: "ic07", png: macPngs.get(128) },
      { type: "ic08", png: macPngs.get(256) },
      { type: "ic09", png: macPngs.get(512) },
      { type: "ic10", png: macPngs.get(1024) },
      { type: "ic11", png: macPngs.get(32) },
      { type: "ic12", png: macPngs.get(64) },
      { type: "ic13", png: macPngs.get(256) },
      { type: "ic14", png: macPngs.get(512) },
    ];
    writeFileSync(join(desktopIconsDir, "icon.icns"), encodeIcns(icnsEntries));

    // 4. Windows .ico (full-bleed 3% margin so taskbar/explorer icons stay crisp at 16–256px).
    const icoSizes = [16, 24, 32, 48, 64, 128, 256];
    const icoEntries = icoSizes.map((size) => ({
      size,
      png: renderSquircleIcon(decoded, bounds, size, 0.03),
    }));
    writeFileSync(join(desktopIconsDir, "icon.ico"), encodeIco(icoEntries));

    console.log(
      "Generated Suxuan icons successfully in desktop/resources/icons/ and src/frontend/public/",
    );
  } finally {
    rmSync(tempDir, { recursive: true, force: true });
  }
}

buildIcons();
