import { PageSearch, ThisPageSections } from './PageSections';

/** The page in the active tab (`#/page`): search, this page and related; hidden while unsupported. */
export function ThisPageView() {
  return (
    <>
      <PageSearch />
      <ThisPageSections clip />
    </>
  );
}
