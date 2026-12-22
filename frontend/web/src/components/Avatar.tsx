// Avatars: the picture of a person or a space, or a letter when there is none. The name is always beside them.
import { useState } from 'react';
import type { User } from '../types';
import { safeAvatarUrl } from '../urls';

type AvatarUser = Partial<Pick<User, 'avatar' | 'nickname' | 'name' | 'username' | 'email'>>;

/** The picture, or the first letter of the name while there is none and when it cannot be shown. */
function Face({ src, name }: { src: string; name: string }) {
  const [broken, setBroken] = useState('');
  return src && src !== broken ? <img src={src} alt="" onError={() => setBroken(src)} /> : <>{(name.trim() || '?').charAt(0).toUpperCase()}</>;
}

/** The square avatar of the design system: the photo, or the first letter of the name on an ink ground. */
export function AvatarSquare({ user, size }: { user: AvatarUser; size?: 'm' | 'l' }) {
  const display = user.nickname || user.name || user.username || user.email || '?';
  return <span className={`ds-av${size ? ` ds-av-${size}` : ''}`} aria-hidden="true"><Face src={safeAvatarUrl(user.avatar)} name={display} /></span>;
}

/** The avatar of an organization or an enterprise: its logo, or its letter on paper with an ink edge. */
export function AvatarSpace({ name, logo, size }: { name: string; logo?: string; size?: 'm' | 'l' }) {
  return <span className={`ds-av ds-av-space${size ? ` ds-av-${size}` : ''}`} aria-hidden="true"><Face src={safeAvatarUrl(logo)} name={name} /></span>;
}
