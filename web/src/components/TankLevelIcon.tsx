export function TankLevelIcon({ level }: { level: string }) {
  const bars = ['empty', 'low', 'medium', 'high'].indexOf(level);
  if (bars < 0) return null;
  return (
    <svg aria-hidden="true" className={`size-4 shrink-0 ${bars === 0 ? 'text-destructive' : 'text-muted-foreground'}`} viewBox="0 0 16 16" fill="none">
      <rect x="2.5" y="1.5" width="11" height="13" rx="2" stroke="currentColor" />
      {[0, 1, 2].slice(0, bars).map(i => (
        <rect key={i} x="4.5" y={10.5 - i * 3.5} width="7" height="2" rx="0.5" fill="currentColor" />
      ))}
    </svg>
  );
}
