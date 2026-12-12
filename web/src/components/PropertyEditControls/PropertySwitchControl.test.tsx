import { describe, it, expect, vi } from 'vitest';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { PropertySwitchControl } from './PropertySwitchControl';

describe('PropertySwitchControl', () => {
  const mockOnChange = vi.fn();

  beforeEach(() => {
    mockOnChange.mockClear();
  });

  it('should render switch with on state', () => {
    render(
      <PropertySwitchControl
        value="on"
        onChange={mockOnChange}
        disabled={false}
        testId="test-switch"
      />
    );

    const switchElement = screen.getByTestId('test-switch');
    expect(switchElement).toBeInTheDocument();
    expect(switchElement).toHaveAttribute('aria-checked', 'true');
  });

  it('should render switch with off state', () => {
    render(
      <PropertySwitchControl
        value="off"
        onChange={mockOnChange}
        disabled={false}
        testId="test-switch"
      />
    );

    const switchElement = screen.getByTestId('test-switch');
    expect(switchElement).toHaveAttribute('aria-checked', 'false');
  });

  it('should call onChange with "off" when toggled from on', async () => {
    render(
      <PropertySwitchControl
        value="on"
        onChange={mockOnChange}
        disabled={false}
        testId="test-switch"
      />
    );

    const switchElement = screen.getByTestId('test-switch');
    fireEvent.click(switchElement);

    await waitFor(() => {
      expect(mockOnChange).toHaveBeenCalledWith('off');
    });
  });

  it('should call onChange with "on" when toggled from off', async () => {
    render(
      <PropertySwitchControl
        value="off"
        onChange={mockOnChange}
        disabled={false}
        testId="test-switch"
      />
    );

    const switchElement = screen.getByTestId('test-switch');
    fireEvent.click(switchElement);

    await waitFor(() => {
      expect(mockOnChange).toHaveBeenCalledWith('on');
    });
  });

  it('should be disabled when disabled prop is true', () => {
    render(
      <PropertySwitchControl
        value="on"
        onChange={mockOnChange}
        disabled={true}
        testId="test-switch"
      />
    );

    const switchElement = screen.getByTestId('test-switch');
    expect(switchElement).toBeDisabled();
  });

  it('should have correct styling classes', () => {
    render(
      <PropertySwitchControl
        value="on"
        onChange={mockOnChange}
        disabled={false}
        testId="test-switch"
      />
    );

    const switchElement = screen.getByTestId('test-switch');
    expect(switchElement).toHaveClass('data-[state=checked]:bg-green-600');
    expect(switchElement).toHaveClass('data-[state=unchecked]:bg-gray-400');
  });

  describe('pending / slow / error status', () => {
    it('shows a spinner and disables the switch while pending', () => {
      render(
        <PropertySwitchControl value="on" onChange={mockOnChange} disabled={false} pending testId="test-switch" />
      );
      expect(screen.getByTestId('test-switch')).toBeDisabled();
      expect(screen.getByTestId('test-switch-pending')).toBeInTheDocument();
      expect(screen.queryByTestId('test-switch-slow')).not.toBeInTheDocument();
    });

    it('shows a waiting message when the response is slow', () => {
      render(
        <PropertySwitchControl value="on" onChange={mockOnChange} disabled={false} pending slow testId="test-switch" />
      );
      expect(screen.getByTestId('test-switch-slow')).toBeInTheDocument();
    });

    it('shows an error indicator with the message', () => {
      render(
        <PropertySwitchControl value="off" onChange={mockOnChange} disabled={false} error="timed out" testId="test-switch" />
      );
      const errorEl = screen.getByTestId('test-switch-error');
      expect(errorEl).toHaveAttribute('title', 'timed out');
      expect(screen.getByTestId('test-switch')).not.toBeDisabled();
    });

    it('shows nothing extra in the normal state', () => {
      render(
        <PropertySwitchControl value="on" onChange={mockOnChange} disabled={false} testId="test-switch" />
      );
      expect(screen.queryByTestId('test-switch-pending')).not.toBeInTheDocument();
      expect(screen.queryByTestId('test-switch-error')).not.toBeInTheDocument();
    });
  });
});
