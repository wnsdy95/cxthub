import { useId } from 'react';
import { CONVERSATION_MODES, type ConversationMode } from '../conversationView';
import { useT } from '../i18n';

/**
 * What the conversation shows, as a segmented control: what was said, only the prompts, or everything. The one
 * control for it, wherever a conversation is read.
 */
export function ConversationModes({ mode, setMode }: { mode: ConversationMode; setMode: (mode: ConversationMode) => void }) {
  const t = useT();
  const name = useId();
  return (
    <fieldset className="ds-seg">
      <legend className="ds-vh">{t('anchored.viewMode')}</legend>
      {CONVERSATION_MODES.map(value => (
        <label key={value}><input type="radio" name={name} value={value} checked={mode === value} onChange={() => setMode(value)} />{t(`anchored.viewMode_${value}`)}</label>
      ))}
    </fieldset>
  );
}
