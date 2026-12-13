import { useThisPage } from '../../data/hooks';
import { ObjectList } from './ListSection';

/** Objects captured from the page in the active tab (`#/page`); hidden while unsupported. */
export function ThisPageView() {
  const rows = useThisPage();
  if (!rows.supported) return null;
  return <ObjectList label="This page" rows={rows} empty="Nothing from this page yet." />;
}
