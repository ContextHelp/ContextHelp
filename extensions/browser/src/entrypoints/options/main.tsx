import { createRoot } from 'react-dom/client';
import '../../ui/styles.css';
import { reportBrave } from '../../open-in';
import { settingsService } from '../../services/settings';
import { Options } from './Options';

// Automatic "Open ctxt in" needs to know Brave; the worker may lack navigator.brave.
void reportBrave(navigator, (brave) => settingsService.get().noteBrave(brave));

createRoot(document.getElementById('root')!).render(<Options />);
