import { readFile } from "node:fs/promises";
import { join } from "node:path";
import type { ReactElement } from "react";
import { ImageResponse } from "next/og";

export const socialImageSize = { width: 1200, height: 630 };

// ImageResponse renders outside the page, so it cannot use the font from the root layout.
const fontFiles = [
  { file: "PublicSans-Regular.ttf", weight: 400 },
  { file: "PublicSans-ExtraBold.ttf", weight: 800 },
] as const;

export async function socialImage(content: ReactElement, headers?: HeadersInit) {
  const fonts = await Promise.all(fontFiles.map(async ({ file, weight }) => ({
    name: "Public Sans",
    data: await readFile(join(process.cwd(), "assets", file)),
    weight,
  })));

  return new ImageResponse(
    <div style={{
      display: "flex", flexDirection: "column", justifyContent: "space-between", width: "100%", height: "100%",
      backgroundColor: "#F6F7F5", color: "#172033", fontFamily: "Public Sans", padding: "58px 72px 72px",
    }}>
      <span style={{ fontSize: 34, fontWeight: 800 }}>Sitecard</span>
      {content}
    </div>,
    { ...socialImageSize, fonts, headers },
  );
}
