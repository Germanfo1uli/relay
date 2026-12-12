import { ImageResponse } from "next/og";

export const dynamic = "force-static";

export const size = { width: 120, height: 63 };
export const contentType = "image/png";

export default function OpenGraphImage() {
  return new ImageResponse(
    <div style={{ display: "flex", padding: 8, background: "#6248dc", color: "white" }}>
      Relay
    </div>,
    size,
  );
}
