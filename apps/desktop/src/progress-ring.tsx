export function ProgressRing({ value, total, label, caption }: {
  value: number; total: number; label: string; caption: string;
}) {
  const ratio = Math.min(1, Math.max(0, value / total));
  return <div className="progress-ring" role="progressbar" aria-label={label}
    aria-valuemin={0} aria-valuemax={total} aria-valuenow={value} aria-valuetext={caption}>
    <svg viewBox="0 0 42 42" aria-hidden="true">
      <circle className="progress-ring-track" cx="21" cy="21" r="17"/>
      {ratio > 0 && <circle className="progress-ring-fill" cx="21" cy="21" r="17"
        pathLength="100" strokeDasharray={`${ratio * 100} 100`} transform="rotate(-90 21 21)"/>}
    </svg>
    <span aria-hidden="true">{caption}</span>
  </div>;
}
