import "./site.css";

export const metadata = {
  title: "Relay export fixture",
  metadataBase: new URL("https://portfolio.relay-tunnels.test"),
};

export default function Layout({ children }) {
  return <html lang="en"><body>{children}</body></html>;
}
