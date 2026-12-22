// Copyright (c) 2026 Accenture, All Rights Reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.
//
import { useRef, useState } from 'react';
import { Alert, Box, Checkbox, FormControlLabel, Typography } from '@mui/material';
import {
  activeRunsOf,
  destroyMirrorVolume,
  MirrorApiError,
  recreateMirrorVolume,
  type ActiveRun,
  type MirrorList,
  type MirrorVolume,
} from './api';
import { ConfirmNameDialog } from './ConfirmNameDialog';
import type { Loaded } from './useMirrorsData';
import {
  actionApplies,
  formatGiB,
  mirrorsOnVolume,
  shortList,
  volumeIdentity,
  type VolumeAction,
} from './volumeLogic';

const CHANGED =
  'The volume or its state has changed since this dialog was opened. It can be a new volume with the same name. Close the dialog and check the state before you start again.';
const NO_IDENTITY =
  'The API does not report since when the volume is in its state, so it cannot be told from a new volume with the same name. It cannot be confirmed here.';
const NOT_LOADED =
  'The current state of the volume could not be loaded, and nothing is sent without it. You can confirm when it is loaded again.';

/** The API has refused the request. Any other failure, also a 5xx, does not tell whether the change has started. */
function isRefusal(error: unknown): error is MirrorApiError {
  return error instanceof MirrorApiError && error.status >= 400 && error.status < 500;
}

interface VolumeDialogProps {
  /** Name of the instance when the dialog was opened: the user types it, and the request sends it. */
  instance: string;
  /** volumeIdentity of the volume that was shown when the dialog was opened. */
  identity: string | null;
  /** The current volume; `error` is set while it cannot be loaded. */
  volume: Loaded<MirrorVolume>;
  mirrors: Loaded<MirrorList>;
  /** Loads the volume. The result is never older than the call; null when the page was left. */
  refresh: () => Promise<Loaded<MirrorVolume> | null>;
  /**
   * The request has ended and the state was loaded again. `error` is null when the API accepted it, else the message of a
   * failure after which the change may have started all the same.
   */
  onDone: (error: string | null) => void;
  onClose: () => void;
}

/**
 * One request at a time, and only for the volume the dialog was opened for. A refusal stays in the dialog; everything else
 * ends it with onDone.
 */
function useVolumeRequest(
  action: VolumeAction,
  { instance, identity, volume, refresh, onDone }: VolumeDialogProps
) {
  // The state of `busy` reaches a second click only after a render.
  const running = useRef(false);
  const [busy, setBusy] = useState(false);
  const [refusal, setRefusal] = useState<MirrorApiError | null>(null);
  const [changed, setChanged] = useState(false);
  const isSame = (now: MirrorVolume) =>
    actionApplies(now, action, instance) && volumeIdentity(now) === identity;

  // Kept once seen, also when the volume looks the same again. During the request the change is usually its own result.
  if (!busy && !changed && volume.data && !isSame(volume.data)) {
    setChanged(true);
  }

  const run = async (send: () => Promise<void>) => {
    if (running.current) {
      return;
    }
    running.current = true;
    setBusy(true);
    setRefusal(null);
    // The volume can have been replaced since the last load: in a hidden tab, during an outage or between two polls.
    const now = await refresh();
    if (!now) {
      return;
    }
    if (now.error !== null || !now.data || !isSame(now.data)) {
      if (now.error === null) {
        setChanged(true);
      }
      running.current = false;
      setBusy(false);
      return;
    }
    let message: string | null = null;
    try {
      await send();
    } catch (e: unknown) {
      if (isRefusal(e)) {
        running.current = false;
        setRefusal(e);
        setBusy(false);
        // The reason can be a state that is newer than the one shown.
        void refresh();
        return;
      }
      message = e instanceof Error ? e.message : 'the request failed';
    }
    await refresh();
    running.current = false;
    onDone(message);
  };

  const blocked =
    identity === null
      ? NO_IDENTITY
      : changed
        ? CHANGED
        : volume.error !== null && !busy
          ? NOT_LOADED
          : null;
  return { busy, refusal, blocked, run };
}

/** Typed confirmation of a destroy. `again` confirms one that is paused because it lost its confirmation. */
export function DestroyVolumeDialog({
  again,
  ...props
}: VolumeDialogProps & {
  again: boolean;
}) {
  const { instance, mirrors, onClose } = props;
  const { busy, refusal, blocked, run } = useVolumeRequest(
    again ? 'confirmDestroyAgain' : 'destroy',
    props
  );
  const [stopRuns, setStopRuns] = useState(false);
  const runs = activeRunsOf(refusal);
  // Only while the last answer was RunsActive. After any other answer the next request asks again.
  const force = runs !== null && stopRuns;

  const confirm = () => {
    setStopRuns(false);
    void run(() => destroyMirrorVolume(instance, force));
  };

  return (
    <ConfirmNameDialog
      title={again ? 'Confirm the destroy again?' : 'Destroy the volume?'}
      name={instance}
      nameLabel="instance name"
      confirmLabel={force ? 'Stop the runs and destroy' : 'Destroy volume'}
      busyLabel="Please wait…"
      busy={busy}
      blocked={blocked}
      error={refusal ? refusal.message : null}
      extra={runs ? <StopRuns runs={runs} checked={stopRuns} onChange={setStopRuns} /> : undefined}
      onConfirm={confirm}
      onClose={onClose}
    >
      <Alert severity="error" role="note">
        This deletes all mirror data for good. It cannot be brought back.
      </Alert>
      {again && (
        <Typography>
          The destroy is paused because it was not confirmed for the instance that is configured
          now. Confirming it deletes this instance.
        </Typography>
      )}
      <Box component="ul" sx={{ m: 0, pl: 3, '& li + li': { mt: 1 }, overflowWrap: 'anywhere' }}>
        <li>
          <LostMirrors mirrors={mirrors} />
        </li>
        <li>
          The Filestore instance {instance} is deleted in Google Cloud with everything on it, also
          when it is older than the module and was adopted.
        </li>
        <li>
          <strong>A destroy cannot be aborted.</strong> Once started it goes on by itself, also when
          you leave the portal. It can take hours while pods still use the volume.
        </li>
      </Box>
    </ConfirmNameDialog>
  );
}

function LostMirrors({ mirrors: { data, error } }: { mirrors: Loaded<MirrorList> }) {
  if (!data) {
    return (
      <>
        <strong>The number of mirrors is not known</strong>
        {error ? ', because the list could not be loaded' : ' yet'}. All of them are lost.
      </>
    );
  }
  const { count, text } = mirrorsOnVolume(data);
  return (
    <>
      <strong>{count === 0 ? 'No mirror is listed' : `${text} will be lost`}</strong>
      {count === 0
        ? '. Everything that is on the volume is lost all the same.'
        : '. Mirrors without an active run do not hold the destroy back.'}
      {error ? ' The list could not be loaded again, so this can be out of date.' : ''}
    </>
  );
}

/** The second confirmation of a destroy: only this sends `force`. */
function StopRuns({
  runs,
  checked,
  onChange,
}: {
  runs: ActiveRun[];
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <Box>
      <Typography variant="body2">
        Wait for the {runs.length > 1 ? `${runs.length} runs` : 'run'} and try again, or stop
        everything that runs. A stopped run is not finished later.
      </Typography>
      <FormControlLabel
        control={<Checkbox checked={checked} onChange={(e) => onChange(e.target.checked)} />}
        label="Stop all active and requested runs (force)"
      />
    </Box>
  );
}

/** Typed confirmation of a new volume after a destroy. */
export function RecreateVolumeDialog(props: VolumeDialogProps) {
  const { instance, volume, mirrors, onClose } = props;
  const { busy, refusal, blocked, run } = useVolumeRequest('recreate', props);
  const left = (mirrors.data?.items ?? []).filter((m) => m.managed).map((m) => m.name);

  return (
    <ConfirmNameDialog
      title="Recreate the volume?"
      name={instance}
      nameLabel="instance name"
      confirmLabel="Recreate volume"
      confirmColor="primary"
      busyLabel="Please wait…"
      busy={busy}
      blocked={blocked}
      error={refusal ? refusal.message : null}
      onConfirm={() => void run(() => recreateMirrorVolume(instance))}
      onClose={onClose}
    >
      <Typography sx={{ overflowWrap: 'anywhere' }}>
        This creates a new, empty Filestore instance {instance}
        {volume.data ? ` with ${formatGiB(volume.data.requestedCapacityGb)}` : ''}. The old data
        does not come back: the mirrors have to be created and synced again.
      </Typography>
      {left.length > 0 && (
        <Alert severity="warning" role="note" sx={{ overflowWrap: 'anywhere' }}>
          The volume cannot be recreated while mirrors exist: {shortList(left)}. Delete them first,
          without purge, for example with <code>horizon mirror delete NAME</code>.
        </Alert>
      )}
    </ConfirmNameDialog>
  );
}
