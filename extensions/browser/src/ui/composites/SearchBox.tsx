import { Search } from 'lucide-react';
import { cn } from '../lib/cn';
import { Input } from '../primitives/input';
import { IconButton } from './IconButton';

export interface SearchBoxProps {
  value: string;
  onChange: (value: string) => void;
  /** Called with the trimmed query on submit; never with an empty one. */
  onSubmit: (query: string) => void;
  placeholder?: string;
  /** A search is running: nothing submits, by the button or by Enter in the field. */
  busy?: boolean;
  label?: string;
  /** Longest query the field takes. */
  maxLength?: number;
  className?: string;
}

/** Search field with a submit button; fills the width of its container. */
export function SearchBox({
  value,
  onChange,
  onSubmit,
  placeholder = 'Search or RSQL',
  busy = false,
  label = 'Search',
  maxLength,
  className,
}: SearchBoxProps) {
  return (
    <form
      role="search"
      className={cn('flex w-full min-w-0 items-center gap-2', className)}
      onSubmit={(e) => {
        e.preventDefault();
        if (busy) return;
        const q = value.trim();
        if (q) onSubmit(q);
      }}
    >
      <Input
        type="search"
        aria-label={label}
        placeholder={placeholder}
        value={value}
        maxLength={maxLength}
        onChange={(e) => onChange(e.target.value)}
        className="min-w-0 flex-1 font-mono"
      />
      <IconButton type="submit" icon={Search} label={label} disabled={busy} />
    </form>
  );
}
