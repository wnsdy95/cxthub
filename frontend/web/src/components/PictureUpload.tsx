// Choosing a picture of a person or a space (SPEC.md section 31): the picture as it stands, a file button and Remove.
import { useId, useState, type ReactNode } from 'react';
import { useT } from '../i18n';
import { FileButton } from './Form';

/** A picture that could not be used, said in the reader's language. */
class PictureFailure extends Error {}

/** Reduces a picture to a 256px square JPEG data URL (cut to the middle), so that the record it is kept in stays small (server limit ~700KB). */
export async function resizeToDataURL(file: File, t: ReturnType<typeof useT>, size = 256): Promise<string> {
  const url = URL.createObjectURL(file);
  try {
    const img = await new Promise<HTMLImageElement>((res, rej) => {
      const im = new Image();
      im.onload = () => res(im);
      im.onerror = () => rej(new PictureFailure(t('settings.imgReadFail')));
      im.src = url;
    });
    const canvas = document.createElement('canvas');
    canvas.width = size;
    canvas.height = size;
    const ctx = canvas.getContext('2d');
    if (!ctx) throw new PictureFailure(t('settings.imgProcessFail'));
    const s = Math.min(img.width, img.height);
    ctx.drawImage(img, (img.width - s) / 2, (img.height - s) / 2, s, s, 0, 0, size, size);
    return canvas.toDataURL('image/jpeg', 0.85);
  } finally {
    URL.revokeObjectURL(url);
  }
}

/** `children` is the large avatar as it will be saved. */
export function PictureUpload({ children, label, accept = 'image/*', chosen, disabled, onPick, onRemove, onBusy }: {
  children: ReactNode;
  label: string;
  accept?: string;
  /** Whether there is a picture to remove. */
  chosen: boolean;
  disabled?: boolean;
  onPick: (picture: string) => void;
  onRemove: () => void;
  onBusy?: (busy: boolean) => void;
}) {
  const t = useT();
  const id = useId();
  const [error, setError] = useState('');
  async function pick(input: HTMLInputElement) {
    const file = input.files?.[0];
    input.value = ''; // The same file may be chosen again.
    if (!file) return;
    setError('');
    onBusy?.(true);
    try {
      onPick(await resizeToDataURL(file, t));
    } catch (failure) {
      setError(failure instanceof PictureFailure ? failure.message : t('settings.imgProcessFail'));
    } finally {
      onBusy?.(false);
    }
  }
  return (
    <div className="ds-stack ds-stack-s">
      <div className="ds-upload">
        {children}
        <div className="ds-row">
          <FileButton small={false} accept={accept} disabled={disabled} aria-describedby={error ? id : undefined} onChange={(event) => void pick(event.currentTarget)}>{label}</FileButton>
          {chosen && <button type="button" className="ds-btn" disabled={disabled} onClick={() => { setError(''); onRemove(); }}>{t('common.remove')}</button>}
        </div>
      </div>
      {error && <p className="ds-err" id={id} role="alert">{error}</p>}
    </div>
  );
}
