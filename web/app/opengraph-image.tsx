import { socialImage, socialImageSize } from "./social-image";

export const alt = "Sitecard gives websites a grade and shows what to fix first.";
export const size = socialImageSize;
export const contentType = "image/png";

export default function LandingImage() {
  return socialImage(
    <div style={{ display: "flex", flexDirection: "column", gap: 24 }}>
      <span style={{ fontSize: 76, fontWeight: 800, letterSpacing: -2, lineHeight: 1.1, maxWidth: 935 }}>
        A grade for any website, with the fixes behind it.
      </span>
      <span style={{ color: "#4A5568", fontSize: 31 }}>
        Checks security headers, SSL and DNS, site software, and page speed.
      </span>
    </div>,
  );
}
