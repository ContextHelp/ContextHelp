import type { OriginTarget as Browser } from '@exo/permissions';
import { serverName } from '../../models/server-name';
import type { OpenIn } from '../../open-in';
import { DEFAULT_INSTANCE_NAME } from '../../settings';
import { STANCE_LABEL } from '../../ui/stance';
import type { SettingsView } from '../../worker/settings';

/** "Open ctxt in" choices as the browser names them: Firefox calls its panel the sidebar. */
export function openInLabel(v: OpenIn, browser: Browser): string {
  if (v === 'window') return 'Window';
  return browser === 'firefox' ? 'Sidebar' : 'Side panel';
}

/** The Servers row: the one server, named as the header pill names it, marked active. */
export function serversSummary(v: SettingsView): string {
  if (v.serverUrl.status !== 'ok') return 'Server setting unreadable';
  const name = serverName(v.serverUrl.value, v.instanceName.status === 'ok' ? v.instanceName.value : null, DEFAULT_INSTANCE_NAME);
  return `${name ?? 'No server'} (active) · 1 server`;
}

/** The Defaults row: profile, the default stance, pipeline. */
export function defaultsSummary(v: SettingsView): string {
  const profile = v.defaultProfile.status === 'ok' && v.defaultProfile.value ? `Profile ${v.defaultProfile.value}` : 'server profile';
  const pipeline = v.defaultPipeline.status === 'ok' && v.defaultPipeline.value ? `pipeline ${v.defaultPipeline.value}` : 'server pipeline';
  const highlight = v.defaultHighlightStance.status === 'ok' ? v.defaultHighlightStance.value : null;
  const other = v.defaultStance.status === 'ok' ? v.defaultStance.value : null;
  const stance = highlight
    ? `highlights ${STANCE_LABEL[highlight]}`
    : other
      ? `captures ${STANCE_LABEL[other]}`
      : 'no default stance';
  return `${profile} · ${stance} · ${pipeline}`;
}

/** The Open ctxt in row: the choice. */
export function openInSummary(v: SettingsView, browser: Browser): string {
  return v.openIn.status === 'ok' ? openInLabel(v.openIn.value, browser) : 'Setting unreadable';
}

/** The Privacy row: lookups, the redaction preset, and whether domain lists limit captures. */
export function privacySummary(v: SettingsView): string {
  const lookups = v.lookupsEnabled.status === 'ok' && v.lookupsEnabled.value ? 'on' : 'off';
  const preset = v.redactPreset.status === 'ok' ? v.redactPreset.value : 'default';
  const parts = [`Page lookups ${lookups}`, `redaction ${preset}`];
  if (v.domainAllow.status !== 'ok' || v.domainDeny.status !== 'ok') parts.push('domains unreadable');
  else if (v.domainAllow.value.length > 0 || v.domainDeny.value.length > 0) parts.push('domains');
  return parts.join(' · ');
}
