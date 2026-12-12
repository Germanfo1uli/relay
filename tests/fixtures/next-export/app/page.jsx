import Link from "next/link";
import { Interaction } from "./interaction";

export default function Home() {
  return <main>
    <h1>Relay Next.js fixture</h1>
    <img src="/fixture.svg" width="100" height="48" alt="Relay fixture" />
    <Interaction />
    <Link href="/about/">About</Link>
  </main>;
}
