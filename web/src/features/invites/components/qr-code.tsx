import { useMemo, type ReactNode } from "react";
import { encodeQr } from "./qr.js";

// The quiet zone the standard asks for around the code, in modules.
const QUIET = 4;

type QrCodeProps = Readonly<{ text: string; label: string }>;

// Always dark on white, whatever the colour scheme: cameras expect it.
export function QrCode({ text, label }: QrCodeProps): ReactNode {
  const matrix = useMemo(() => encodeQr(text), [text]);
  if (matrix === undefined) {
    return null;
  }
  const side = matrix.length + QUIET * 2;
  const path = matrix
    .flatMap((row, y) =>
      row.map((dark, x) =>
        dark ? `M${String(x + QUIET)} ${String(y + QUIET)}h1v1h-1z` : "",
      ),
    )
    .join("");
  return (
    <svg
      className="qr-code"
      role="img"
      aria-label={label}
      viewBox={`0 0 ${String(side)} ${String(side)}`}
      shapeRendering="crispEdges"
    >
      <rect width={side} height={side} fill="#ffffff" />
      <path d={path} fill="#000000" />
    </svg>
  );
}
