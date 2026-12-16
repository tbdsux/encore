/**
 * The Host PIN (plan §8.3) on screen: setting it on the Controller, and entering it to host, on a
 * Controller that lost its host token or role, or on a guest's phone.
 */
import { Button, cn, Dialog, DialogContent, focusRing, Switch, useToast } from '@encore/ui';
import { useMutation } from '@tanstack/react-query';
import { useState } from 'react';

import { enterHostPin } from './api';
import {
  becomeHost,
  guestById,
  type RoomHandle,
  type Session,
  updateRoomSettings,
  useHostToken,
} from './room';

/** Four digits, then `submit`; shows what went wrong under them (a wrong PIN, a lockout). */
export function HostPinForm({
  label,
  action,
  submit,
  onDone,
}: {
  label: string;
  action: string;
  submit: (pin: string) => Promise<unknown>;
  onDone?: () => void;
}) {
  const [pin, setPin] = useState('');
  const check = useMutation({ mutationFn: () => submit(pin), onSuccess: onDone });
  return (
    <form
      className="grid gap-3"
      onSubmit={(event) => {
        event.preventDefault();
        check.mutate();
      }}
    >
      <input
        type="password"
        inputMode="numeric"
        autoComplete="off"
        aria-label={label}
        placeholder="••••"
        maxLength={4}
        value={pin}
        onChange={(event) => setPin(event.target.value.replace(/\D/g, '').slice(0, 4))}
        className={cn(
          'h-touch w-full rounded-full border border-line-strong bg-surface-sunken px-5 text-center text-2xl tracking-[0.5em] placeholder:text-fg-muted',
          focusRing,
        )}
      />
      {check.error && (
        <p role="alert" className="text-sm text-danger">
          {check.error.message}
        </p>
      )}
      <Button type="submit" disabled={pin.length !== 4 || check.isPending}>
        {action}
      </Button>
    </form>
  );
}

/** The Controller's Host PIN switch: turning it on, or changing it, asks for the new PIN. */
export function HostPinSetting({ session, enabled }: { session?: Session; enabled: boolean }) {
  const toast = useToast();
  const [open, setOpen] = useState(false);
  const turnOff = useMutation({
    mutationFn: () => updateRoomSettings(session!, { hostPinEnabled: false }),
    onError: (error) =>
      toast.add({ title: 'Couldn’t turn the host PIN off', description: error.message }),
  });
  if (!session) return null;
  return (
    <div className="flex items-center gap-2 px-4 pb-2">
      <Switch
        label="Host PIN"
        checked={enabled}
        disabled={turnOff.isPending}
        onCheckedChange={(on) => (on ? setOpen(true) : turnOff.mutate())}
      />
      {enabled && (
        <Button size="sm" variant="ghost" onClick={() => setOpen(true)}>
          Change
        </Button>
      )}
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent
          title={enabled ? 'Change the host PIN' : 'Turn on a host PIN'}
          description="With a PIN, only the host skips songs, removes other people’s requests and changes the library or the party’s settings. This screen stays the host; a guest hosts by entering it."
        >
          <HostPinForm
            label="New 4-digit PIN"
            action={enabled ? 'Change PIN' : 'Turn on'}
            submit={async (pin) => {
              await updateRoomSettings(session, { hostPinEnabled: true, hostPin: pin });
              await enterHostPin(pin); // the new PIN ended this screen's host token too
            }}
            onDone={() => setOpen(false)}
          />
        </DialogContent>
      </Dialog>
    </div>
  );
}

/**
 * Asks the Controller's user for the host PIN when this screen can't act as the host: the PIN is
 * on and it has no host token (a new PIN, a restart after it expired), or another screen set a
 * PIN and it lost the host's role. With the PIN off, it just hosts again.
 */
export function HostLock({ room }: { room: RoomHandle }) {
  const token = useHostToken();
  const [dismissed, setDismissed] = useState(false);
  const me = guestById(room.state, room.session?.guestId ?? '');
  const isHost = me?.deviceRole === 'host';
  const pinOn = room.status === 'pin' || !!room.state?.settings.hostPinEnabled;
  const locked =
    room.status === 'pin' || (room.status === 'live' && (!isHost || (pinOn && !token)));
  if (!locked) return null;
  const host = async (pin?: string) => {
    if (pin) await enterHostPin(pin);
    if (!isHost) {
      await becomeHost('host');
      room.rejoin();
    }
  };
  return (
    <>
      {dismissed && (
        <Button size="sm" onClick={() => setDismissed(false)}>
          {pinOn ? 'Enter host PIN' : 'Host again'}
        </Button>
      )}
      <Dialog open={!dismissed} onOpenChange={(open) => setDismissed(!open)}>
        <DialogContent
          title="Host the party"
          description={
            pinOn
              ? 'The party has a host PIN. Enter it to skip songs, manage the queue and change the library from this screen.'
              : 'Another screen is the host now. Host from this one too?'
          }
        >
          {pinOn ? (
            <HostPinForm label="Host PIN" action="Host" submit={host} />
          ) : (
            <HostAgain onHost={() => host()} />
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}

function HostAgain({ onHost }: { onHost: () => Promise<void> }) {
  const again = useMutation({ mutationFn: onHost });
  return (
    <div className="grid gap-3">
      {again.error && (
        <p role="alert" className="text-sm text-danger">
          {again.error.message}
        </p>
      )}
      <Button disabled={again.isPending} onClick={() => again.mutate()}>
        Host
      </Button>
    </div>
  );
}
