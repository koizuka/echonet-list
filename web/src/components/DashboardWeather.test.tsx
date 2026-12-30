import { afterEach, expect, it, vi } from 'vitest';
import { act, fireEvent, render as rtlRender, screen } from '@testing-library/react';
import { TooltipProvider } from '@/components/ui/tooltip';
import { DashboardWeather } from './DashboardWeather';

const render = (ui: React.ReactElement) => rtlRender(ui, {
  wrapper: ({ children }) => <TooltipProvider delayDuration={0}>{children}</TooltipProvider>,
});

afterEach(() => { vi.unstubAllGlobals(); vi.useRealTimers(); vi.restoreAllMocks(); });

it('shows a single summary with JST observations and a separate forecast despite browser clock skew', async () => {
  vi.spyOn(Date, 'now').mockReturnValue(Date.parse('2026-01-01T23:00:00Z'));
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json({
    name: 'Test', temperature: 0, humidity: 85,
    observed: '2026-01-01T22:10:00Z', forecast: '晴れ',
  }, { headers: { Date: 'Thu, 01 Jan 2026 22:11:00 GMT' } })));
  const { container } = render(<DashboardWeather />);
  await screen.findByText('Test');
  const summary = container.querySelector('summary');
  expect(summary).toHaveTextContent('0.0°C');
  expect(summary).toHaveTextContent('85%');
  expect(summary).toHaveTextContent('07:10');
  expect(summary).toHaveTextContent(/Forecast|予報/);
  expect(container.querySelector('details')).not.toHaveAttribute('open');
});

it('retains fresh data on failure, retries after a minute and clears on 204', async () => {
  vi.useFakeTimers();
  const data = { name: 'Test', observed: new Date().toISOString(), humidity: 80, temperature: 5 };
  const fetch = vi.fn()
    .mockResolvedValueOnce(Response.json(data))
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce(new Response(null, { status: 503 }))
    .mockResolvedValueOnce(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetch);
  const { container } = render(<DashboardWeather />);
  const advance = async (minutes: number) => {
    await act(async () => { await vi.advanceTimersByTimeAsync(minutes * 60_000); });
  };
  await advance(0);
  expect(screen.getByText('Test')).toBeInTheDocument();
  await advance(5);
  expect(fetch).toHaveBeenCalledTimes(2);
  await advance(1);
  expect(fetch).toHaveBeenCalledTimes(3);
  expect(screen.getByText('Test')).toBeInTheDocument();
  await advance(1);
  expect(fetch).toHaveBeenCalledTimes(4);
  expect(container).toBeEmptyDOMElement();
});

it('expires a cached observation while a refresh is pending', async () => {
  vi.useFakeTimers();
  const observed = new Date(Date.now() - 28 * 60_000).toISOString();
  vi.stubGlobal('fetch', vi.fn()
    .mockResolvedValueOnce(Response.json({ name: 'Test', observed }))
    .mockReturnValue(new Promise(() => {})));
  const { container } = render(<DashboardWeather />);
  await act(async () => { await vi.advanceTimersByTimeAsync(0); });
  expect(screen.getByText('Test')).toBeInTheDocument();
  await act(async () => { await vi.advanceTimersByTimeAsync(120_000); });
  expect(container).toBeEmptyDOMElement();
});

it.each([
  ['晴れ', 'text-amber-500'],
  ['晴れ時々くもり', 'text-amber-500 [&>path:last-child]:stroke-slate-500'],
  ['くもり', 'text-slate-500'],
  ['くもり時々雨', 'text-blue-600'],
  ['雪', 'text-cyan-500'],
])('colors the forecast icon for %s', async (forecast, color) => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json({
    name: 'Test', temperature: 0, humidity: 85, observed: new Date().toISOString(), forecast,
  })));
  render(<DashboardWeather />);
  expect(await screen.findByLabelText(forecast)).toHaveClass(color);
});

it.each([
  ['mouse', true],
  ['touch', false],
])('shows the forecast tooltip on %s hover: %s', async (pointerType, shown) => {
  const forecast = 'くもり時々雨';
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json({
    name: 'Test', temperature: 0, humidity: 85, observed: new Date().toISOString(), forecast,
  })));
  const { container } = render(<DashboardWeather />);
  const icon = await screen.findByLabelText(forecast);
  // jsdom has no PointerEvent.pointerType, so set it by hand.
  const event = new MouseEvent('pointermove', { bubbles: true });
  Object.defineProperty(event, 'pointerType', { value: pointerType });
  fireEvent(icon, event);
  if (shown) expect(await screen.findByRole('tooltip')).toHaveTextContent(forecast);
  else expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
  expect(container.querySelector('details')).not.toHaveAttribute('open');
});
