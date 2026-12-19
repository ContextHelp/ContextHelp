/** @jest-environment node */
import { serverName } from './server-name';

describe('server name', () => {
  it('a set name, trimmed', () => {
    expect(serverName('https://ctxt.example.test', '  Home ', 'default')).toBe('Home');
  });

  it('the host while no name is set: empty, the unnamed default, or unreadable', () => {
    expect(serverName('https://ctxt.example.test', '', 'default')).toBe('ctxt.example.test');
    expect(serverName('https://ctxt.example.test', ' default ', 'default')).toBe('ctxt.example.test');
    expect(serverName('https://ctxt.example.test', null, 'default')).toBe('ctxt.example.test');
  });

  it('the host keeps its port; credentials, path and query never show', () => {
    expect(serverName('http://me:secret@127.0.0.1:8081/api?token=x', null, 'default')).toBe('127.0.0.1:8081');
    expect(serverName('me:secret@example.com:8080/x?token=y', null, 'default')).toBe('example.com:8080');
  });

  it('none when no host is left', () => {
    expect(serverName('', 'Home', 'default')).toBeNull();
    expect(serverName('   ', null, 'default')).toBeNull();
  });
});
