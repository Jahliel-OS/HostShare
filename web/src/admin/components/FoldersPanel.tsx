import { useState, type FormEvent } from 'react';
import {
  addFolder,
  AdminApiError,
  deleteFolder,
  formatCount,
  rescanFolders,
  type SharedFolderItem,
} from '../api';

interface FoldersPanelProps {
  folders: SharedFolderItem[];
  onRefresh: () => Promise<void>;
}

export function FoldersPanel({ folders, onRefresh }: FoldersPanelProps) {
  const [pathInput, setPathInput] = useState('');
  const [labelInput, setLabelInput] = useState('');
  const [submitting, setSubmitting] = useState(false);
  const [rescanning, setRescanning] = useState(false);
  const [removingId, setRemovingId] = useState<number | null>(null);
  const [feedback, setFeedback] = useState<string | null>(null);
  const [errorText, setErrorText] = useState<string | null>(null);

  async function handleAddFolder(e: FormEvent<HTMLFormElement>) {
    e.preventDefault();
    setFeedback(null);
    setErrorText(null);
    const trimmed = pathInput.trim();
    if (!trimmed) {
      setErrorText('Enter an absolute local directory path to share.');
      return;
    }

    setSubmitting(true);
    try {
      const created = await addFolder(trimmed, labelInput.trim() || undefined);
      setPathInput('');
      setLabelInput('');
      await onRefresh();
      setFeedback(
        `Shared "${created.label}" (${formatCount(created.file_count)} files indexed; live fsnotify watching enabled).`,
      );
    } catch (err: unknown) {
      setErrorText(err instanceof AdminApiError ? err.message : 'Failed to add shared folder.');
    } finally {
      setSubmitting(false);
    }
  }

  async function handleRemove(folder: SharedFolderItem) {
    setFeedback(null);
    setErrorText(null);
    setRemovingId(folder.id);
    try {
      await deleteFolder(folder.id);
      await onRefresh();
      setFeedback(`Removed "${folder.label}" from shared roots and pruned its indexed files.`);
    } catch (err: unknown) {
      setErrorText(err instanceof AdminApiError ? err.message : 'Failed to remove shared folder.');
    } finally {
      setRemovingId(null);
    }
  }

  async function handleRescanAll() {
    setFeedback(null);
    setErrorText(null);
    setRescanning(true);
    try {
      const stats = await rescanFolders();
      await onRefresh();
      setFeedback(
        `Catalog rescanned: ${formatCount(stats.indexed)} indexed, ${formatCount(stats.pruned)} pruned.`,
      );
    } catch (err: unknown) {
      setErrorText(err instanceof AdminApiError ? err.message : 'Rescan failed.');
    } finally {
      setRescanning(false);
    }
  }

  return (
    <div className="eu-stack-md">
      <section className="ha-card" aria-label="Register shared folder">
        <div className="ha-section-head">
          <h2 className="ha-section-title">
            ADD SHARED DIRECTORY
            <span className="ha-section-jp">共有領域登録</span>
          </h2>
          <button
            type="button"
            className="eu-btn ha-btn-sm"
            disabled={rescanning}
            onClick={() => void handleRescanAll()}
          >
            {rescanning ? 'SCANNING...' : 'RESCAN ALL'}
          </button>
        </div>

        <form className="eu-stack-sm" onSubmit={(e) => void handleAddFolder(e)}>
          <div className="ha-form-grid">
            <div className="eu-field">
              <label className="eu-field-label" htmlFor="ha-folder-path">
                LOCAL FOLDER PATH
              </label>
              <div className="eu-input-group">
                <input
                  id="ha-folder-path"
                  type="text"
                  className="eu-input"
                  value={pathInput}
                  onChange={(e) => setPathInput(e.target.value)}
                  placeholder="C:\Users\you\Videos\Shared"
                  required
                />
                {pathInput && (
                  <button
                    type="button"
                    className="eu-input-clear"
                    aria-label="Clear folder path"
                    onClick={() => setPathInput('')}
                  >
                    CLR
                  </button>
                )}
              </div>
            </div>

            <div className="eu-field">
              <label className="eu-field-label" htmlFor="ha-folder-label">
                DISPLAY LABEL (OPTIONAL)
              </label>
              <input
                id="ha-folder-label"
                type="text"
                className="eu-input"
                maxLength={64}
                value={labelInput}
                onChange={(e) => setLabelInput(e.target.value)}
                placeholder="Movie Night Vault"
              />
            </div>
          </div>

          {feedback && (
            <div className="ha-feedback" role="status">
              {feedback}
            </div>
          )}
          {errorText && (
            <div className="ha-feedback-err" role="alert">
              {errorText}
            </div>
          )}

          <div className="ha-actions-row">
            <span className="eu-inline-meta">
              ROOT-JAIL ENFORCED · SYMLINK ESCAPES BLOCKED · LIVE FSNOTIFY ACTIVE
            </span>
            <button
              type="submit"
              className="eu-btn"
              data-variant="primary"
              disabled={submitting}
            >
              {submitting ? 'INDEXING...' : 'ADD FOLDER'}
            </button>
          </div>
        </form>
      </section>

      <section className="ha-card" aria-label="Configured shared folders">
        <div className="ha-section-head">
          <h2 className="ha-section-title">
            ACTIVE SHARED ROOTS ({formatCount(folders.length)})
            <span className="ha-section-jp">登録一覧</span>
          </h2>
        </div>

        {folders.length === 0 ? (
          <div className="ha-empty">
            No shared folders configured. Add a local folder above to start indexing files.
          </div>
        ) : (
          <div className="eu-table-wrap">
            <table className="eu-table">
              <thead>
                <tr>
                  <th scope="col">LABEL</th>
                  <th scope="col">LOCAL PATH</th>
                  <th scope="col">FILES</th>
                  <th scope="col">ACTION</th>
                </tr>
              </thead>
              <tbody>
                {folders.map((folder) => (
                  <tr key={folder.id}>
                    <td className="ha-cell-wrap">
                      <strong>{folder.label}</strong>
                    </td>
                    <td className="ha-cell-wrap eu-td-mono">{folder.path}</td>
                    <td className="ha-cell-num eu-td-mono">{formatCount(folder.file_count)}</td>
                    <td className="ha-cell-actions">
                      <button
                        type="button"
                        className="eu-btn ha-btn-sm"
                        data-variant="emergency"
                        disabled={removingId === folder.id}
                        onClick={() => void handleRemove(folder)}
                      >
                        {removingId === folder.id ? 'REMOVING...' : 'REMOVE'}
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>
    </div>
  );
}
