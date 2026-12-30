import { useEffect, useState } from 'react';
import { ChevronDown, Cloud, CloudRain, CloudSnow, CloudSun, Droplet, Sun } from 'lucide-react';
import { Tooltip, TooltipContent, TooltipTrigger } from '@/components/ui/tooltip';
import { getCurrentLocale } from '@/libs/languageHelper';

interface Report {
  name: string;
  observed: string;
  temperature: number | null;
  humidity: number | null;
  forecast: string;
}

function ForecastIcon({ text }: { text: string }) {
  const props = { size: 16, "aria-label": text };
  if (/雪|みぞれ/.test(text)) return <CloudSnow {...props} className="text-cyan-500 dark:text-cyan-300" />;
  if (/雨/.test(text)) return <CloudRain {...props} className="text-blue-600 dark:text-blue-400" />;
  if (/晴/.test(text)) {
    const sun = 'text-amber-500 dark:text-amber-400';
    // The last path of CloudSun is the cloud; gray it out so only the sun is amber.
    return /くもり|曇/.test(text)
      ? <CloudSun {...props} className={`${sun} [&>path:last-child]:stroke-slate-500 dark:[&>path:last-child]:stroke-slate-400`} />
      : <Sun {...props} className={sun} />;
  }
  return <Cloud {...props} className="text-slate-500 dark:text-slate-400" />;
}

export function DashboardWeather() {
  const [report, setReport] = useState<Report | null>(null);
  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let timer: ReturnType<typeof setTimeout>;
    let expiry: ReturnType<typeof setTimeout>;
    const minute = 60_000;
    async function refresh() {
      let delay = minute;
      try {
        const response = await fetch('/api/weather', { signal });
        if (signal.aborted) return;
        if (response.status === 204) {
          clearTimeout(expiry);
          setReport(null);
          delay = 5 * minute;
        } else if (response.status === 200) {
          const data = await response.json() as Report;
          const serverTime = Date.parse(response.headers.get('Date') ?? '');
          const now = Number.isFinite(serverTime) ? serverTime : Date.now();
          const remaining = Math.min(30 * minute, Date.parse(data.observed) + 30 * minute - now);
          if (!signal.aborted && remaining > 0) {
            clearTimeout(expiry);
            setReport(data);
            expiry = setTimeout(() => setReport(null), remaining);
            delay = Math.min(5 * minute, remaining);
          }
        }
      } catch {
        // Keep the last observation until its independent expiry timer fires.
      } finally {
        if (!signal.aborted) timer = setTimeout(() => void refresh(), delay);
      }
    }
    void refresh();
    return () => {
      controller.abort();
      clearTimeout(timer);
      clearTimeout(expiry);
    };
  }, []);

  if (!report) return null;
  const { name, observed, temperature, humidity, forecast } = report;
  const ja = getCurrentLocale() === 'ja';
  const time = new Date(observed).toLocaleTimeString('en-GB', {
    hour: '2-digit', minute: '2-digit', timeZone: 'Asia/Tokyo',
  });

  return (
    <details className="group mb-1 px-1 text-xs text-muted-foreground">
      <summary className="flex min-h-7 cursor-pointer list-none items-center gap-2 whitespace-nowrap tabular-nums [&::-webkit-details-marker]:hidden">
        <span className="truncate font-medium">{name}</span>
        {forecast && (
          // Radix ignores touch pointers, so touch devices keep using tap-to-expand only.
          <Tooltip>
            <TooltipTrigger asChild>
              <span className="flex shrink-0 items-center gap-1">
                <ForecastIcon text={forecast} />
                {ja ? '予報' : 'Forecast'}
              </span>
            </TooltipTrigger>
            <TooltipContent className="max-w-xs whitespace-normal">
              <span lang="ja">{forecast}</span>
            </TooltipContent>
          </Tooltip>
        )}
        <span className="ml-auto text-sm font-medium text-foreground">
          {temperature == null ? '—' : temperature.toFixed(1)}°C
        </span>
        <span className="flex items-center gap-0.5 text-foreground">
          <span className="sr-only">{ja ? '湿度' : 'Humidity'}</span>
          <Droplet size={13} aria-hidden="true" className="text-sky-600 dark:text-sky-400" />
          {humidity ?? '—'}%
        </span>
        <time dateTime={observed}>{time}</time>
        <ChevronDown size={12} className="shrink-0 group-open:rotate-180" aria-hidden="true" />
      </summary>
      <div className="pb-1 leading-5">
        <a className="underline" href="https://www.jma.go.jp/bosai/amedas/" target="_blank" rel="noreferrer">
          {ja ? '気象庁 アメダス' : 'JMA AMeDAS'}
        </a>
        {ja ? `　${name} で ${time} に観測（日本時間）` : ` · ${name} at ${time} JST`}
        {forecast && <p>{ja ? '今日の地域予報' : 'Area forecast for today (Japanese)'}　<span lang="ja">{forecast}</span></p>}
      </div>
    </details>
  );
}
