import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expect, it, vi } from 'vitest';
import { BlindControl } from './BlindControl';

vi.mock('@/libs/languageHelper', () => ({ getCurrentLocale: () => 'ja' }));

async function openControl() {
  const apply = vi.fn().mockResolvedValue(undefined);
  render(<BlindControl name="Window" position={36} disabled={false} apply={apply} />);
  await userEvent.click(screen.getByText('開閉を調整'));
  const slider = screen.getByRole('slider');
  slider.setPointerCapture = vi.fn();
  slider.getBoundingClientRect = () => new DOMRect(0, 0, 216, 44);
  return { apply, slider };
}

it.each(['mouse', 'touch'])('previews %s positions and sends only the release position', async pointerType => {
  const { slider, apply } = await openControl();
  const pointer = { pointerType, pointerId: 7, isPrimary: true, button: 0, clientY: 22 };
  if (pointerType === 'mouse') {
    fireEvent.pointerMove(slider, { ...pointer, clientX: 108 });
    expect(screen.getByText('全開 100%')).toBeInTheDocument();
    fireEvent.pointerLeave(slider, pointer);
    expect(screen.getByText('下向き 72%')).toBeInTheDocument();
  }
  fireEvent.pointerDown(slider, { ...pointer, clientX: 44 });
  expect(screen.getByText('下向き 36%')).toBeInTheDocument();
  fireEvent.pointerMove(slider, { ...pointer, clientX: 160 });
  expect(screen.getByText('上向き 48%')).toBeInTheDocument();
  expect(apply).not.toHaveBeenCalled();
  fireEvent.pointerUp(slider, { ...pointer, clientX: 158 });
  fireEvent.click(slider);
  expect(apply).toHaveBeenCalledExactlyOnceWith(75);
});

it('does not send a canceled drag or a release outside the track', async () => {
  const { slider, apply } = await openControl();
  const p = { pointerType: 'touch', pointerId: 3, isPrimary: true, button: 0, clientX: 108 };
  fireEvent.pointerDown(slider, p);
  fireEvent.pointerCancel(slider, p);
  fireEvent.pointerUp(slider, p);
  fireEvent.pointerDown(slider, p);
  fireEvent.pointerUp(slider, { ...p, clientY: 150 });
  expect(apply).not.toHaveBeenCalled();
  expect(screen.getByText('下向き 72%')).toBeInTheDocument();
});
