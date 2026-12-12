"use client";

import { useEffect, useState } from "react";

export function Interaction() {
  const [count, setCount] = useState(0);
  const [intro, setIntro] = useState(false);

  useEffect(() => {
    if (matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    setIntro(true);
    const timeout = setTimeout(() => setIntro(false), 4800);
    return () => clearTimeout(timeout);
  }, []);

  return <>
    {intro && <div className="intro" data-testid="intro" aria-hidden="true" />}
    <button onClick={() => setCount(value => value + 1)}>Count {count}</button>
    <p>HMR baseline</p>
  </>;
}
