import {
  AlertDialog,
  AlertDialogBackdrop,
  AlertDialogClose,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogTitle,
} from '@ui-sdk/react/alert-dialog';

interface KillSwitchDialogProps {
  open: boolean;
  domain: string;
  activeClients: number;
  busy: boolean;
  onOpenChange: (open: boolean) => void;
  onConfirmOffline: () => void;
}

export function KillSwitchDialog({
  open,
  domain,
  activeClients,
  busy,
  onOpenChange,
  onConfirmOffline,
}: KillSwitchDialogProps) {
  return (
    <AlertDialog open={open} onOpenChange={(next) => onOpenChange(next)}>
      <AlertDialogBackdrop className="eu-dialog-backdrop" />
      <AlertDialogContent inline className="eu-dialog" data-variant="emergency">
        <div className="eu-dialog-hazard" aria-hidden="true" />
        <div className="eu-dialog-inner">
          <span className="eu-dialog-jp" aria-hidden="true">
            緊急停止
          </span>
          <AlertDialogTitle className="eu-dialog-title">
            EMERGENCY KILL SWITCH // GO OFFLINE
          </AlertDialogTitle>
          <AlertDialogDescription className="eu-dialog-desc">
            Taking <strong>{domain}</strong> offline immediately broadcasts a{' '}
            <code>shutting_down</code> notice to{' '}
            <strong>{activeClients}</strong> connected client(s), pauses active downloads and
            streams, and closes the external transport listener. This localhost Admin Console
            remains available so you can restore service at any time.
          </AlertDialogDescription>

          <div className="eu-dialog-actions">
            <AlertDialogClose className="eu-btn" disabled={busy}>
              CANCEL
            </AlertDialogClose>
            <button
              type="button"
              className="eu-btn"
              data-variant="emergency"
              disabled={busy}
              onClick={onConfirmOffline}
            >
              {busy ? 'SHUTTING DOWN...' : 'CONFIRM GO OFFLINE'}
            </button>
          </div>
        </div>
      </AlertDialogContent>
    </AlertDialog>
  );
}
