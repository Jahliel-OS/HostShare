import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { ClientApp } from './client/ClientApp';
import './client/styles.css';

const rootEl = document.getElementById('root');
if (!rootEl) {
  throw new Error('Root element #root not found');
}

createRoot(rootEl).render(
  <StrictMode>
    <ClientApp />
  </StrictMode>,
);
