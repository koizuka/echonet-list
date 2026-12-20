import { afterEach, expect, it, vi } from 'vitest';
import { render, screen, waitFor } from '@testing-library/react';
import { DashboardWeather } from './DashboardWeather';

afterEach(() => { vi.unstubAllGlobals(); });

it('shows a single summary with JST observations and a separate forecast', async () => {
  vi.stubGlobal('fetch', vi.fn().mockResolvedValue(Response.json({
    name: 'Test', temperature: 0, humidity: 85,
    observed: '2026-01-01T22:10:00Z', forecast: '晴れ',
  })));
  const { container } = render(<DashboardWeather />);
  await screen.findByText('Test');
  const summary = container.querySelector('summary');
  expect(summary).toHaveTextContent('0.0°C');
  expect(summary).toHaveTextContent('85%');
  expect(summary).toHaveTextContent('07:10');
  expect(summary).toHaveTextContent(/Forecast|予報/);
  expect(container.querySelector('details')).not.toHaveAttribute('open');
});

it('takes no space when disabled', async () => {
  const fetch = vi.fn().mockResolvedValue(new Response(null, { status: 204 }));
  vi.stubGlobal('fetch', fetch);
  const { container } = render(<DashboardWeather />);
  await waitFor(() => expect(fetch).toHaveBeenCalled());
  expect(container).toBeEmptyDOMElement();
});
