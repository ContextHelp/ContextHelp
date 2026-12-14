import { fireEvent, render, screen } from '@testing-library/react';
import { StancePicker } from '../../ui/composites/StancePicker';
import { STANCES, type Stance } from '../../ui/stance';
import { StanceFilter, stanceCounts } from './StanceFilter';

const mine = (stance: Stance | null) => ({ stance, own: true });
const theirs = { stance: null, own: false };

describe('stance filter (FR-11 a)', () => {
  it("counts match the caller's own captures per stance; someone else's and none count toward no value", () => {
    const items = [mine('agree'), mine('agree'), mine('disagree'), mine(null), theirs, { stance: 'agree' as const, own: false }];
    expect(stanceCounts(items)).toEqual({ agree: 2, 'lean-agree': 0, neutral: 0, 'lean-disagree': 0, disagree: 1 });
  });

  it('shows a count per value and All; a value no capture holds is dimmed and cannot be picked', () => {
    const onChange = jest.fn();
    render(
      <StanceFilter
        counts={{ agree: 2, 'lean-agree': 0, neutral: 0, 'lean-disagree': 0, disagree: 1 }}
        total={5}
        value={null}
        onChange={onChange}
      />,
    );
    const group = screen.getByRole('radiogroup', { name: 'Filter by stance' });
    expect(group).toBeTruthy();
    expect(screen.getByRole('radio', { name: 'All 5' }).getAttribute('aria-checked')).toBe('true');
    expect((screen.getByRole('radio', { name: 'Agree 2' }) as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByRole('radio', { name: 'Disagree 1' }) as HTMLButtonElement).disabled).toBe(false);
    for (const label of ['Lean agree 0', 'Neutral 0', 'Lean disagree 0']) {
      expect((screen.getByRole('radio', { name: label }) as HTMLButtonElement).disabled).toBe(true);
    }
    expect(screen.getAllByRole('radio')).toHaveLength(STANCES.length + 1);
    fireEvent.click(screen.getByRole('radio', { name: 'Lean agree 0' }));
    expect(onChange).not.toHaveBeenCalled();
  });

  it('picking a value narrows to it; All shows every capture again', () => {
    const onChange = jest.fn();
    const counts = { agree: 2, 'lean-agree': 0, neutral: 0, 'lean-disagree': 0, disagree: 1 };
    const { rerender } = render(<StanceFilter counts={counts} total={3} value={null} onChange={onChange} />);
    fireEvent.click(screen.getByRole('radio', { name: 'Disagree 1' }));
    expect(onChange).toHaveBeenLastCalledWith('disagree');
    rerender(<StanceFilter counts={counts} total={3} value="disagree" onChange={onChange} />);
    expect(screen.getByRole('radio', { name: 'Disagree 1' }).getAttribute('aria-checked')).toBe('true');
    // Picking the shown value again keeps it.
    fireEvent.click(screen.getByRole('radio', { name: 'Disagree 1' }));
    expect(onChange).toHaveBeenCalledTimes(1);
    fireEvent.click(screen.getByRole('radio', { name: 'All 3' }));
    expect(onChange).toHaveBeenLastCalledWith(null);
  });

  it('keys 1–5 pick a stance as in the stance picker; one no capture holds is not picked', () => {
    const onChange = jest.fn();
    render(<StanceFilter counts={{ agree: 1, 'lean-agree': 0, neutral: 0, 'lean-disagree': 0, disagree: 2 }} total={3} value={null} onChange={onChange} />);
    const group = screen.getByRole('radiogroup', { name: 'Filter by stance' });
    fireEvent.keyDown(group, { key: '5' });
    fireEvent.keyDown(group, { key: '2' });
    fireEvent.keyDown(group, { key: '1', ctrlKey: true });
    expect(onChange.mock.calls).toEqual([['disagree']]);
  });

  it('carries each stance as swatch and icon from the shared tokens, no hex', () => {
    const { container } = render(
      <StanceFilter counts={{ agree: 1, 'lean-agree': 1, neutral: 1, 'lean-disagree': 1, disagree: 1 }} total={5} value={null} onChange={() => {}} />,
    );
    for (const s of STANCES) expect(container.querySelector(`.bg-stance-${s} svg`)).toBeTruthy();
    expect(container.innerHTML).not.toMatch(/#[0-9a-f]{3,8}\b/i);
  });

  it("picked item and swatch look as the stance picker's", () => {
    const counts = { agree: 2, 'lean-agree': 0, neutral: 0, 'lean-disagree': 0, disagree: 1 };
    const { unmount } = render(<StanceFilter counts={counts} total={3} value="agree" onChange={() => {}} />);
    const filterItem = screen.getByRole('radio', { name: 'Agree 2' });
    const filter = { item: filterItem.className, swatch: filterItem.querySelector('[aria-hidden]')!.className };
    unmount();
    render(<StancePicker value="agree" onChange={() => {}} />);
    const pickerItem = screen.getByRole('radio', { name: 'Agree' });
    expect(filter).toEqual({ item: pickerItem.className, swatch: pickerItem.querySelector('[aria-hidden]')!.className });
  });
});
