/**
 * The music folders the library scans, on screen: the Library's folder button lists them, with
 * their state, and adds and removes them. The desktop app picks a folder with its own dialog; a
 * browser browses the folders of the computer Encore runs on.
 */
import { Button, cn, Dialog, DialogContent, focusRing, Tooltip, useToast } from '@encore/ui';
import {
  keepPreviousData,
  type QueryClient,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useState } from 'react';

import {
  addMusicFolder,
  folderListingQuery,
  type MusicFolder,
  musicFoldersQuery,
  removeMusicFolder,
} from './api';
import { FolderIcon } from './icons';
import { usePlatform } from './platform';

/** Refetches what a folder change changes: the folders and the library. */
const refresh = (client: QueryClient) =>
  Promise.all([
    client.invalidateQueries({ queryKey: musicFoldersQuery.queryKey }),
    client.invalidateQueries({ queryKey: ['songs'] }),
  ]);

const songCount = (songs: number) => `${songs.toLocaleString()} ${songs === 1 ? 'song' : 'songs'}`;

const badge = 'shrink-0 rounded-xs border border-line-strong px-1 text-xs text-fg-secondary';

/** The Library's folder button and the Music folders dialog it opens. */
export function MusicFolders() {
  const [open, setOpen] = useState(false);
  // While open, song counts climb as a new folder is scanned, and drives come and go.
  const folders = useQuery({ ...musicFoldersQuery, enabled: open, refetchInterval: 5000 });
  const queryClient = useQueryClient();
  const toast = useToast();
  const remove = useMutation({
    mutationFn: (folder: MusicFolder) => removeMusicFolder(folder.id),
    onSuccess: (_, folder) =>
      toast.add({
        title: 'Folder removed',
        description: `Its songs left your library. The files in ${folder.path} stay as they are.`,
      }),
    onError: (error) =>
      toast.add({ title: 'Couldn’t remove this folder', description: error.message }),
    onSettled: () => refresh(queryClient),
  });

  return (
    <>
      <Tooltip content="Music folders">
        <Button
          size="icon"
          variant="ghost"
          className="size-8"
          aria-label="Music folders"
          onClick={() => setOpen(true)}
        >
          <FolderIcon className="size-4" />
        </Button>
      </Tooltip>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent
          title="Music folders"
          description="Encore plays the songs in these folders and keeps scanning them. Removing a folder only takes its songs out of the library: its files stay."
          className="max-w-lg"
        >
          {folders.data?.length ? (
            <ul className="-mx-2 grid max-h-80 overflow-y-auto">
              {folders.data.map((folder) => (
                <li key={folder.id} className="flex items-center gap-3 rounded-md p-2">
                  <FolderIcon className="size-4 shrink-0 text-fg-muted" />
                  <span className="grid min-w-0 flex-1">
                    {/* Cut at the start, so a long path still shows the folder's own name. */}
                    <span
                      className="truncate text-left font-semibold [direction:rtl]"
                      title={folder.path}
                    >
                      <bdi>{folder.path}</bdi>
                    </span>
                    <span
                      className={cn(
                        'text-sm',
                        folder.connected ? 'text-fg-secondary' : 'text-warning',
                      )}
                    >
                      <span className="sr-only">, </span>
                      {folder.connected ? songCount(folder.songs) : 'Drive not connected'}
                    </span>
                  </span>
                  {folder.pinned ? (
                    <span className={badge}>
                      <span className="sr-only">, </span>Set at startup
                    </span>
                  ) : (
                    <Button
                      size="sm"
                      variant="ghost"
                      aria-label={`Remove ${folder.path}`}
                      disabled={remove.isPending && remove.variables.id === folder.id}
                      onClick={() => remove.mutate(folder)}
                    >
                      Remove
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-fg-secondary">
              {folders.isPending
                ? 'Loading the music folders…'
                : folders.error
                  ? folders.error.message
                  : 'No music folders yet. Add the folder your music is in.'}
            </p>
          )}
          <div className="flex justify-end">
            <AddFolder />
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}

/**
 * Add folder: the desktop app's own dialog picks the folder; a browser browses the folders of the
 * computer Encore runs on. Either way the server adds it and scans it at once.
 */
export function AddFolder() {
  const platform = usePlatform();
  const [browsing, setBrowsing] = useState(false);
  const queryClient = useQueryClient();
  const toast = useToast();
  const add = useMutation({
    // No path: the native dialog asks for one; cancelling it adds nothing.
    mutationFn: async (path?: string) => {
      const chosen = path ?? (await platform.pickFolder?.());
      return chosen ? addMusicFolder(chosen) : null;
    },
    onSuccess: (folder) => {
      if (!folder) return;
      setBrowsing(false);
      toast.add({
        title: 'Folder added',
        description: `Songs in ${folder.path} show up as Encore finds them.`,
      });
    },
    onError: (error) =>
      toast.add({ title: 'Couldn’t add this folder', description: error.message }),
    onSettled: () => refresh(queryClient),
  });

  return (
    <>
      <Button
        size="sm"
        variant="secondary"
        disabled={add.isPending}
        onClick={() => (platform.pickFolder ? add.mutate(undefined) : setBrowsing(true))}
      >
        <FolderIcon className="size-4" />
        Add folder
      </Button>
      {!platform.pickFolder && (
        <Dialog open={browsing} onOpenChange={setBrowsing}>
          <DialogContent
            title="Add a music folder"
            description="Folders on the computer Encore runs on."
            className="max-w-lg"
          >
            {browsing && (
              <FolderBrowser adding={add.isPending} onAdd={(path) => add.mutate(path)} />
            )}
          </DialogContent>
        </Dialog>
      )}
    </>
  );
}

const row = cn(
  'flex w-full items-center gap-3 rounded-md p-2 text-left transition-colors duration-(--encore-duration-fast) hover:bg-surface-raised',
  focusRing,
);

/**
 * The folders of the computer Encore runs on, from the places to start from (home, each drive,
 * the whole computer): a click goes into a folder, Up to the one holding it, and Add this folder
 * adds the one shown.
 */
function FolderBrowser({ adding, onAdd }: { adding: boolean; onAdd: (path: string) => void }) {
  // '' is the places to start from; `back` is where a folder that can't be listed returns to.
  const [path, setPath] = useState('');
  const [back, setBack] = useState('');
  const listing = useQuery({ ...folderListingQuery(path), placeholderData: keepPreviousData });
  const shown = listing.data;
  const go = (to: string) => {
    setBack(shown?.path ?? '');
    setPath(to);
  };
  // Up from a drive's root goes back to the places.
  const up = shown?.path ? (shown.parent ?? '') : undefined;

  return (
    // min-w-0, here and on the path's row: a long path is cut short instead of widening the dialog.
    <div className="grid min-w-0 gap-3">
      <div className="flex min-h-8 min-w-0 items-center gap-2">
        {up !== undefined && (
          <Button size="sm" variant="ghost" onClick={() => go(up)}>
            Up
          </Button>
        )}
        <p
          className="min-w-0 flex-1 truncate text-left text-sm font-semibold [direction:rtl]"
          title={shown?.path}
        >
          <bdi>{(shown ? shown.path : path) || 'Places'}</bdi>
        </p>
      </div>
      {listing.error ? (
        <div className="grid justify-items-start gap-2">
          <p role="alert" className="text-sm text-danger">
            {listing.error.message}
          </p>
          <Button size="sm" variant="ghost" onClick={() => setPath(back)}>
            Back
          </Button>
        </div>
      ) : shown?.folders.length ? (
        <ul aria-label="Folders" className="-mx-2 max-h-72 overflow-y-auto">
          {shown.folders.map((folder) => (
            <li key={folder.path}>
              <button type="button" className={row} onClick={() => go(folder.path)}>
                <FolderIcon className="size-4 shrink-0 text-fg-muted" />
                <span className="truncate">{folder.name}</span>
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-sm text-fg-secondary">
          {listing.isPending ? 'Loading the folders…' : 'No folders in here.'}
        </p>
      )}
      <Button
        disabled={!shown?.path || listing.isPlaceholderData || adding}
        onClick={() => shown && onAdd(shown.path)}
      >
        Add this folder
      </Button>
    </div>
  );
}
