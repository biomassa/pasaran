# Joplin sync protocol: notes for a third-party (Go) client

Source: Joplin `master` at commit `805e1a0737c6e098ff702d1f0d514c58a2bb41d8` (2 Dec 2026), sparse clone at
`/tmp/joplin-src/j`. Every claim below cites `file:line` relative to `packages/lib/` unless shown otherwise.
This is a paraphrase written for implementation. No code is copied.

Not covered here (you already have it): the JED01 envelope, KeyV1/StringV1/FileV1, `BaseItem.serialize` /
`unserialize`, and the `keepKeys` list in `serializeForSync`.

Notation: **[UNCERTAIN]** marks a point the source does not settle, or one that comes from outside the source.

---

## 0. Big surprises (read first)

1. **Locks are switched off in current Joplin.** `LockHandler.enabled_` defaults to `false`, and every
   method returns early when it is false. The code also *throws* if someone turns it on
   (`services/synchronizer/LockHandler.ts:152, 204-207, 229-231, 289-292, 380-383, 458-461, 477-480`). A comment in
   `Synchronizer.ts:648-650` confirms that "Sync locks are disabled". So **there is no mutual exclusion
   between clients.** Nothing in `locks/` is written or read. See section 3.
2. **The delete-remote step runs before the upload step**, even though the comments number them the other
   way round (`Synchronizer.ts:772-787` comes before `811-1113`).
3. **Conflict notes are uploaded now.** Notes with `is_conflict=1` *and* a non-empty `conflict_original_id`
   *and* an empty `share_id` are synced like normal notes (`models/BaseItem.ts:827`). Do not treat
   `is_conflict` notes as local-only.
4. **Joplin's own info.json writer drops unknown top-level keys.** `SyncInfo.load` reads only known keys and
   `toObject` writes only known keys (`services/synchronizer/syncInfoUtils.ts:454-467, 498-525`).
5. **Note lock (`is_locked`, JLD01 body, `noteLockKey` in info.json) is a new feature.** A client that edits a
   locked note's body or `is_locked` will corrupt it. Older Joplin versions are refused through `appMinVersion`.
   See section 6.4.
6. **Dropbox app folder.** Joplin uses base path `''` inside *its own* Dropbox app sandbox, which shows up as
   `/Apps/Joplin` (`SyncTargetDropbox.ts` `initFileApi`: `appDir = ''`; `readme/apps/sync/dropbox.md`). A
   third-party Dropbox app gets a *different* sandbox (`/Apps/<YourApp>`). See section 8.

---

## 1. Remote layout

All paths are relative to the sync root. For Dropbox that is the app-folder root, and every path is sent as
`/<path>` (`file-api-driver-dropbox.js:18-21`).

| Path | What | Source |
|---|---|---|
| `info.json` | SyncInfo (section 2). Its presence is how a target counts as "valid". | `syncInfoUtils.ts:133-170` |
| `<32 hex>.md` | One file per sync item (note, folder, resource metadata, tag, note_tag, revision, legacy master key). The file name is `<id>.md`. | `models/BaseItem.ts:182-197` |
| `.resource/<id>` | Resource blob. No extension. Encrypted with FileV1 when E2EE is on. | `services/synchronizer/utils/resourceRemotePath.ts`, `utils/types.ts:3-7` |
| `locks/` | Legacy lock directory. Created on setup and never used while locks are off. | `MigrationHandler.ts:102-106`, `migrations/2.ts` |
| `temp/` | Scratch space. `FileApi.remoteDate()` writes `temp/timeCheck<random>.txt` here and deletes it again (this happens whenever an API call fails, through `lockErrorStatus_` then `currentDate`). | `file-api.ts:211-233`, `Synchronizer.ts:370-383, 403`, `LockHandler.ts:376-378` |
| `.sync/version.txt` | Legacy. Contains `2`. Kept so that pre-info.json clients know they are outdated. | `migrations/2.ts` |
| `.sync/readme.txt` | Legacy explanation text. | `migrations/2.ts` |
| `.lock/` | Legacy empty directory (created by migration 1). | `migrations/1.ts` |

**How a path maps to an id:** `pathToId` takes the last path component, removes everything from the first `.`
onwards, then takes the part after the last `-` (`BaseItem.ts:254-261`). For `<id>.md` this is just `<id>`.

**What counts as an item path:** `isSystemPath` requires that the last component splits on `.` into exactly
two parts, that the first part is 32 characters long, and that the second part is `md`
(`BaseItem.ts:189-197`). The check does not require lowercase hex. The id inside the file must match
`^[a-fA-F0-9]{32}$` and must equal the id taken from the path. Otherwise the item is skipped as `malformedItem`
(`BaseItem.ts:680-682, 702-714`; skip handling at `Synchronizer.ts:911-915, 1286-1289`).

**What a client must ignore:** anything that is not a system path. That covers directories, `info.json`,
`.sync/*`, `locks/*`, `temp/*`, `.resource/*`, `.lock/`, and any other file. In the delta loop Joplin skips
these with `if (!BaseItem.isSystemPath(remote.path)) continue` (`Synchronizer.ts:1205`). `FileApi.list` also
hides dot-files unless asked (`file-api.ts:341-347`). Never delete files you do not recognise.

**Setting up a new target (remote version 0):** `MigrationHandler.upgrade(3)` (`Synchronizer.ts:553-559`,
`MigrationHandler.ts:83-157`) does the following, in order:
1. `mkdir locks`, `mkdir temp` (`MigrationHandler.ts:102-106`).
2. Migration 1: `mkdir .resource`, `.sync`, `.lock`, then put `.sync/version.txt` = `1` (`migrations/1.ts`).
   Then put `info.json` = `{"version":1}` (`MigrationHandler.ts:139-144`).
3. Migration 2: put `.sync/version.txt` = `2` and `.sync/readme.txt`, `mkdir locks`, `mkdir temp`. Then put
   `info.json` = `{"version":2}`.
4. Migration 3: upload the full local SyncInfo with `version: 3` (`migrations/3.ts`).

A Go client that creates a fresh target should reproduce the end state: `info.json` v3,
`.sync/version.txt`=`2`, and the `.resource/`, `locks/`, `temp/` directories.

---

## 2. info.json (SyncInfo, version 3)

### 2.1 Shape

The file is written as `JSON.stringify(toObject(), null, '\t')` (`syncInfoUtils.ts:494-496`). Keys come out in
this order (`syncInfoUtils.ts:454-467`):

```jsonc
{
  "version": 3,                                   // plain int, no wrapper
  "e2ee": { "value": false, "updatedTime": 0 },
  "activeMasterKeyId": { "value": "", "updatedTime": 0 },
  "masterKeys": [ /* MasterKeyEntity, see below */ ],
  "noteLockKey": null,                            // MasterKeyEntity or null; timestamp is its own updated_time
  "syncMigrationId": "",                          // plain string (note-lock key lineage id)
  "ppk": { "value": null, "updatedTime": 0 },     // or { value: PublicPrivateKeyPair, updatedTime }
  "appMinVersion": "3.7.0",                       // plain string
  "revisionServiceEnabled": { "value": true, "updatedTime": 0 },
  "revisionServiceTtlDays": { "value": 90, "updatedTime": 0 }
}
```

Defaults when a key is missing on load (`syncInfoUtils.ts:444-452, 507-516`): version 0, e2ee false/0,
activeMasterKeyId ""/0, masterKeys [], noteLockKey null, syncMigrationId "", ppk null/0, appMinVersion
`"0.0.0"` (**note: the load default is "0.0.0", but a freshly constructed object defaults to the current
constant**, `syncInfoUtils.ts:440, 514`), revisionServiceEnabled true/0, revisionServiceTtlDays 90/0.

**MasterKeyEntity** (`services/e2ee/types.ts:1-13`): `id`, `created_time`, `updated_time`,
`source_application`, `encryption_method` (int: 8=KeyV1 is the default; 6=Custom means encrypted with the ppk;
older ones are 1-5, 7; `EncryptionService.ts:63-75, 103`), `checksum` (only used by SJCL2), `content`,
`enabled` (0/1; a missing value means enabled, `syncInfoUtils.ts:731-734`), `hasBeenUsed` (bool; a missing
value is read as `true`, `syncInfoUtils.ts:518-524`), and optionally `type_` / `appMinVersion`. A newly
generated key has `hasBeenUsed:false` and `source_application` = the app id
(`EncryptionService.ts:338-348`). Its id is a 32-hex uuid (`models/MasterKey.ts:52-57`).

**PublicPrivateKeyPair** (`services/e2ee/ppk/ppk.ts:13-27`):
`{ id: <nanoid>, keySize: 2048, publicKey: string, privateKey: { encryptionMethod: 4, ciphertext: string }, createdTime: ms }`.
See section 6.3.

### 2.2 The `{value, updatedTime}` wrapper

Each setter writes `updatedTime = Date.now()`, but only when the value actually changes
(`syncInfoUtils.ts:548-600`). `noteLockKey` has no wrapper. Its timestamp is the key's own `updated_time` in
snake_case (`syncInfoUtils.ts:632-663`). `version`, `appMinVersion`, `syncMigrationId` and `masterKeys` have no
timestamp. Master keys are compared one by one using each key's `updated_time`.

Values that come from a migration get timestamp `0` on purpose, so that any real change wins later
(`syncInfoUtils.ts:106-128`). A revisionService.* value with timestamp 0 is never copied into local settings
(`Synchronizer.ts:662-671`).

### 2.3 Merge (`mergeSyncInfos`, `syncInfoUtils.ts:364-425`)

s1 is the local copy and s2 is the remote copy. lastS1 and lastS2 are the copies saved at the end of the last
sync. Rules:

- **Timestamped scalars** `e2ee`, `ppk`, `revisionServiceEnabled`, `revisionServiceTtlDays`: take local if
  `local.updatedTime > remote.updatedTime`, otherwise remote. **A tie goes to remote** (`preferLocalOnTie` is
  false; `syncInfoUtils.ts:245-276, 282-291`). Future timestamps get special handling when both last copies
  exist: if one side has a timestamp in the future and *did not change* since the last sync, while the other
  side did change, the side that changed wins (`syncInfoUtils.ts:250-266`).
- **e2ee safety:** if local e2ee is true and the merge result is false, the merge throws
  `e2eeEnabledStateConflict` and sync stops until the user resolves it (`syncInfoUtils.ts:368-374`,
  `Synchronizer.ts:749-751`; resolution `services/e2ee/utils.ts:74-91`).
- **version** = max (`:380`).
- **activeMasterKeyId** (`:321-345`): if both sides have an active key that exists, then an enabled key beats
  a disabled one, and after that a key with `hasBeenUsed` beats one without. Otherwise the timestamp rule above
  decides.
- **masterKeys**: the union by id. When an id is on both sides, the higher `updated_time` wins, and **a tie
  goes to local** (`:347-362, 384-394`).
- **noteLockKey + syncMigrationId** move together (`:396-417`). If only one side has a key, take that side. If
  the ids are the same, the higher `updated_time` wins and a tie goes to local. If the ids differ but the
  lineage (`syncMigrationId`) is the same, remote wins unless a local password reset is waiting to propagate.
  If the lineages differ and there are no local locked notes, remote wins. Otherwise the merge throws (and
  `checkNoteLockKeyConflict` stops the sync earlier anyway, `:783-804`).
- **appMinVersion** = the higher one by `compare-versions`. A tie goes to local (`:419-422`).

After the merge, the active master key gets `hasBeenUsed=true` and `updated_time=now`
(`Synchronizer.ts:634`, `syncInfoUtils.ts:716-729`). If the active key id points to a key that does not exist,
it is cleared to `""` (`fixSyncInfo`, `syncInfoUtils.ts:192-200`).

### 2.4 When info.json is uploaded

Once per sync, before the data phases (`Synchronizer.ts:547-700`):
1. Fetch remote (`fetchSyncInfo`). A missing `info.json` with `.sync/version.txt` present means version 1. If
   both are missing and this client has synced before (it has `sync_items` with `sync_time>0`), it throws the
   **failSafe** error. On an initial sync it means version 0, a new target (`syncInfoUtils.ts:137-186`).
2. Set the target up if version is 0. Then run the version check (section 10), then the appMinVersion check.
3. Compare local and remote with deep equality of `toObject()` (`syncInfoUtils.ts:427-429`). **Only when they
   differ:** merge, re-fetch remote to make sure `noteLockKey` did not change in between, `put info.json`, save
   the merged copy locally, and save it as both "last local" and "last remote" (`Synchronizer.ts:617-680`).
   If they are equal, nothing is uploaded.
4. Joplin also re-checks that `info.json` exists after **every delta page**, and raises failSafe if it is gone
   (`Synchronizer.ts:1162-1167`, `syncInfoUtils.ts:164-170`).

Note: `localSyncInfo()` always forces local appMinVersion to Joplin's constant (`syncInfoUtils.ts:202-210`).
This means a remote with a lower appMinVersion will always differ, and Joplin raises it on the next sync.

### 2.5 appMinVersion

- Current constant: `'3.7.0'` (`syncInfoUtils.ts:54`). "Forward compatible" value: `'3.7.0'`
  (`:67-69`).
- Check (`checkIfCanSync`, `:831-843`): if `appVersion < remote.appMinVersion`, sync is refused with
  `mustUpgradeApp`. The one exception is when `appMinVersion == '3.7.0'` **and** `noteLockKey == null`. That
  exception lets Joplin 3.6 sync with 3.7 targets that do not use note lock. Joplin skips the check when its
  own version is `'unknown'` (`Synchronizer.ts:565-566`).
- **What a third-party client must do:** keep a constant "highest Joplin sync format I fully implement". If
  `remote.appMinVersion` is higher, stop and do not write anything. **[UNCERTAIN / recommendation]** There is
  no field that identifies non-Joplin clients, and no "version to claim" is defined. A raised appMinVersion
  means that items gained properties older clients would drop (`syncInfoUtils.ts:45-51`). So the honest value
  is the Joplin version whose item schema you round-trip without loss. For this source that is `3.7.0`, *if*
  you preserve `is_locked` / `extracted_resource_ids` (section 6.4) and all other fields.
- When you write info.json, never lower `appMinVersion`: use max(remote, yours). The merge would raise it
  anyway, but older clients read the value in between.

### 2.6 Unknown fields

Joplin drops unknown top-level keys when it rewrites the file (point 4 of section 0). Unknown fields *inside*
`masterKeys[]` objects, `noteLockKey` and `ppk.value` survive, because those objects are stored and written
back as they are (`syncInfoUtils.ts:510-513`). Recommendation: your client should keep unknown top-level keys
when it rewrites info.json, but should not depend on Joplin keeping them.

---

## 3. Locks

**Current status: off.** See section 0, point 1. `acquireLock` returns a dummy `nullLock()`, `releaseLock` and
`startAutoLockRefresh` do nothing, and `locks()` returns `[]` (`LockHandler.ts:29-37, 204-205, 380-381,
458-459, 477-478`). The exclusive lock that Joplin "takes" around the info.json upload and around migrations
does nothing as well.

For reference only, here is what the disabled code would do. Older Joplin versions that still had locks on may
write these files. **[UNCERTAIN]**: this snapshot does not show which release turned locks off, because the
clone is shallow.
- File: `locks/<type>_<clientType>_<clientId>.json`. type is 1=Sync or 2=Exclusive, clientType is 1=Desktop,
  2=Mobile or 3=Cli, clientId is the `clientId` setting (`LockHandler.ts:9-19, 184-198`). Content:
  `JSON.stringify({type, clientType, clientId})` with numbers, usually without `updatedTime`
  (`:229-233, 271-275`). The real timestamp is the file's server mtime (`:200-202`). Note:
  `readme/dev/spec/sync_lock.md` says the names are strings ("exclusive"/"sync"), which is **out of date**.
- TTL 3 min, refreshed every 60 s (`:144, 150`). Among several active exclusive locks, the oldest one is valid,
  and on a tie the lowest clientId wins (`:75-92`).
- A sync lock was refused while any exclusive lock was active (`:254-256`). An exclusive lock was refused while
  another client held a sync or exclusive lock (`:334-352`).

**What a Go client must do:** do not write lock files. Ignore `locks/`. Optionally, as a courtesy to very old
clients, skip a sync if a `locks/2_*.json` file has an mtime newer than 3 minutes. **Do not delete other
clients' lock files.** Since nothing provides mutual exclusion, a correct client must tolerate concurrent
writers. Joplin does this through `updated_time` conflict detection (section 4).

---

## 4. `Synchronizer.start` step by step

Default steps are `['update_remote','delete_remote','delta']` (`Synchronizer.ts:454`). Execution order:

### 4.0 Preamble (`:486-764`)
1. Local housekeeping (resource indexing, share maintenance, share_id fix-ups). This is Joplin-internal.
2. `api.initialize()`, temp dir = `temp` (`:538-539`).
3. info.json handling (section 2.4), the appMinVersion check, and a check of the note-lock key lineage. Then,
   if neither side has a ppk and a master password is known, **Joplin generates a ppk** (`:385-393, 574`).
   Then a ppk consistency check (`:702-743`).
4. Acquire the sync lock (a no-op) and start auto-refresh (a no-op) (`:758-764`).

### 4.1 DELETE_REMOTE (`:772-787`, `utils/syncDeleteStep.ts`)
- Read every `deleted_items` row for this sync target (`BaseItem.ts:394-396`).
- Targets that support it (Joplin Server only) delete in batches of 20 (`syncDeleteStep.ts:92-163`). Dropbox
  deletes one at a time: `delete <id>.md`, and for resources also `delete .resource/<id>`
  (`syncDeleteStep.ts:29-44`). Dropbox treats `not_found` as success (`file-api-driver-dropbox.js:210-222`).
- After each delete, remove the `deleted_items` row (`syncDeleteStep.ts:79`, `BaseItem.ts:412-419`).
- The `isReadOnly` handling (download and re-create locally) only applies to shares on Joplin Server
  (`syncDeleteStep.ts:46-73`).

### 4.2 UPLOAD (`:811-1113`)

**Which items** (`BaseItem.itemsThatNeedSync`, `BaseItem.ts:808-903`). Classes are visited in this order:
Note, Folder, Resource, Tag, NoteTag, Revision (MasterKey is excluded, `:813`). The page size is 100. Within a
class:
- First, items **never synced** (no `sync_items` row for this target), newest `updated_time` first.
- Then, items that changed: `sync_time < updated_time OR force_sync = 1`, with `sync_disabled = 0`.
- Filters: notes need `is_conflict = 0 OR (conflict_original_id != '' AND share_id = '')`. Resources need
  `encryption_blob_encrypted = 0`. Every encryptable class needs `encryption_applied = 0`. **Items that are
  still encrypted (not yet decrypted locally) are never uploaded** (`:827-829`).

**Per item** (`Synchronizer.ts:838-1106`):
1. Loop guard: if this path was already handled in this run, throw `processingPathTwice` or
   `changedDuringSync`. If `updated_time` is more than a day in the future, it is a hard error (`:856-867`).
2. `remote = null` if the item was never synced, otherwise `stat(<id>.md)` (`:869`).
3. Decide the action (`:875-938`):
   - The remote does not exist and `local.sync_time` is 0/empty: **createRemote**.
   - The remote does not exist and the item was synced before: someone deleted it remotely while local
     changed. That is a conflict: `noteConflict`, `resourceConflict` or `itemConflict` depending on type. The
     one exception is a resource Joplin wants to re-create for held-back notes (`:879-885`).
   - The remote exists: **download and parse the remote content** (`get`, then `unserializeAndValidate`). The
     file mtime is not trusted (`:892-919`). If `remoteContent.updated_time > local.sync_time`, it is a
     **conflict**. Otherwise it is **updateRemote**.
   - Special case: a local *conflict note* whose remote side also changed is uploaded anyway when the local
     copy is newer (`:940-945`).
   - `type_ == 9` (MasterKey): the action is always null. Master keys are never uploaded as items (`:947-951`).
4. Resources with create/update (`:955-1030`): if the local blob is missing (fetch_status != 2), mark the
   item sync-disabled and skip it. Otherwise prepare the blob (encrypted if E2EE is on, section 5) and
   **upload `.resource/<id>` first**, but only if there is no `sync_items` row, or `sync_time <
   blob_updated_time`, or `force_sync` is set (`:1010-1013`). A file that is too large or rejected marks the
   item sync-disabled (`:1018-1020`).
5. create/update: `serializeForSync` (encrypting if needed), then `put <id>.md` (`:1032-1052`,
   `ItemUploader.ts:39-58`). If Dropbox returns `restricted_content` or `payload_too_large`, the error becomes
   `rejectedByTarget` and the item is marked sync-disabled (`file-api-driver-dropbox.js:199-207`,
   `Synchronizer.ts:1039-1041`).
6. On success, `sync_items.sync_time = local.updated_time` and `remote_item_updated_time = 0`. For notes, the
   "base" (body/title) is also saved for auto-merge (`:1068-1091`).
7. Conflict actions go to `handleConflictAction` (section 4.4).

**ItemUploader batching** only applies when `supportsMultiPut` is true (Joplin Server): bodies are packed into
batches of about 1 MB, resources are excluded, and the pre-uploaded result is reused later (`ItemUploader.ts:22,
60-123`). **Dropbox does not use it.** Each item is a separate `files/upload`.

### 4.3 DELTA (`:1125-1495`)
Loop (`:1135-1461`):
1. `delta('', {context})`. Dropbox has its own delta (section 8). Targets without a delta API use
   `basicDelta` (`file-api.ts:485-671`): it stats everything, compares against the last timestamp context,
   synthesises deletions as the known synced ids that are missing remotely, and has a 90% wipe-out failsafe
   (`file-api.ts:642-649`).
2. Check that `info.json` still exists (failSafe otherwise, `:1167`).
3. Pre-load the local items with those ids and queue downloads for each remote entry (`:1173-1194`). Download
   is skipped only on targets with accurate timestamps (`supportsAccurateTimestamp`). That is Joplin Server
   only, so Dropbox downloads every listed entry.
4. For each remote entry that is a system path (`:1196-1438`):
   - **No local copy:** if not deleted, **createLocal**. If deleted, skip.
   - **Local copy exists, remote deleted:** **deleteLocal**. Folders are only *collected* here and handled at
     the end.
   - **Local copy exists, remote present:** download it. If `content.updated_time >` the *current* local
     `updated_time` (re-read from the DB, `:1269-1271`), **updateLocal**. Otherwise do nothing. (On file system
     / local WebDAV targets there is an extra sync_time write, `:1275-1281`.)
   - **The only field compared is `updated_time` from the parsed item body.** No content comparison happens in
     the delta step.
   - Items that are held back from upload have their own conflict path (`:1241-1255`; this is a
     plaintext-upload confirmation feature and does not apply to Dropbox without E2EE quirks).
5. createLocal / updateLocal (`:1311-1421`):
   - If `user_updated_time` or `user_created_time` is missing, default it to `updated_time` / `created_time`
     (`:1323-1324`).
   - Save with `autoTimestamp:false`, so the remote `updated_time` is kept exactly. In the same transaction,
     set `sync_items.sync_time = min(content.updated_time, now)` (`BaseItem.remoteItemSyncTime`,
     `BaseItem.ts:1226-1229`) and `remote_item_updated_time = remote.updated_time` (the server mtime)
     (`:1337-1343`).
   - Resource: if `size >= maxResourceSize` (100 MB on mobile, unlimited on desktop/CLI, `:182-185`), mark it
     sync-disabled at location REMOTE and skip it. Otherwise set the local blob state to `fetch_status=0`
     (IDLE). **The blob is not downloaded here.** It is fetched later (section 5) (`:1345-1354`).
   - MasterKey item (type 9): add it to the local `masterKeys` only if the id is unknown. Never update an
     existing key from an item (`:1356-1372`).
   - Shared locked note edited by an old client that dropped `is_locked`: the remote change is discarded and
     the local copy is pushed back (`:1374-1380`).
6. deleteLocal: `ItemClass.delete(id, {trackDeleted:false})`, so no `deleted_items` row is created
   (`:1422-1437`).
7. Save the context after each page if the run was not cancelled (`:1440-1460`). The final context goes into
   `outputContext.delta` (`:1463`).
8. **Deferred folder deletes** (`:1473-1490`): for each collected folder, if it still contains notes, those
   notes are set to `is_conflict=1` (`models/Folder.ts:120-123`). Then the folder is deleted with
   `deleteChildren:false, trackDeleted:false`.
9. Clean up orphan `sync_items` rows (`:1492-1494`, `BaseItem.ts:1098-1112`).

### 4.4 Conflict handling (`services/synchronizer/utils/handleConflictAction.ts`)

- **itemConflict** (folders, tags, note_tags, revisions): **the remote copy wins.** If the remote exists, it
  overwrites local, and `sync_time` is set to the remote `updated_time`. If the remote was deleted, local is
  deleted with `deleteChildren:false, trackDeleted:false` (`:30-49`).
- **noteConflict** (`:50-175, 191-227`):
  - If the local note is itself a conflict note, nothing more happens.
  - Otherwise, if either side still has `encryption_cipher_text`, it always counts as a conflict. If neither
    side is encrypted, it counts as a conflict only when the title or body differ. When only other fields
    differ (for example `todo_completed`), the remote copy is taken and no conflict copy is made
    (`Note.mustHandleConflict`, `models/Note.ts:1255-1266`).
  - Optional auto-merge (section 4.6).
  - **Conflict copy:** `Note.createConflictNote(local)` copies the *local* note with a new id, removes `id`,
    `is_shared` and `share_id`, sets `is_conflict=1` and `conflict_original_id=<original id>`, and saves
    without changing timestamps (`models/Note.ts:1455-1463`). The copy **keeps the original `parent_id`**.
    "Conflicts" is a *virtual* folder (`c04f1c7c04f1c7c04f1c7c04f1c7c04f`, `models/utils/getConflictFolderId.ts`,
    `Folder.ts:203-224`) that lists `is_conflict=1` notes (`Note.ts:468-470`). When the remote was deleted,
    `conflict_original_id` is set to `''` (`handleConflictAction.ts:171-173`). Such a copy is never uploaded
    (`BaseItem.ts:827`) and is not tracked when deleted (`BaseItem.ts:345-353, 370`).
  - Then the original id takes the **remote** copy (saved as it is, `sync_time = min(remote.updated_time,
    now)`). If the remote was deleted, the local original is deleted (`:191-238`).
- **resourceConflict** (`:176-189`): only when the remote is gone or `blob_updated_time` differs
  (`models/Resource.ts:517-530`). Joplin duplicates the local resource (new id plus a blob copy), creates a
  note "Attachment conflict: …" in a **real** folder titled `Conflicts (attachments)` (created if missing,
  top-level), sets the original's fetch_status to IDLE, and then overwrites or deletes the original as for
  notes (`Resource.ts:500-541`).

### 4.5 Local state per item (`sync_items`, schema `services/database/types.ts` `sync_items`)

Columns: `sync_target`, `item_type`, `item_id`, `item_location` (1=local, 2=remote), `sync_time`,
`remote_item_updated_time`, `force_sync`, `sync_disabled`, `sync_disabled_reason`, `sync_warning_ignored`,
`base_body`, `base_title`, `base_conflict_note_id`. Writes go through `updateSyncTimeQueries`
(`BaseItem.ts:1018-1051`), which keeps a single row per (target, type, id).

**Minimum a Go client needs:** per item id, `sync_time` (ms), plus a "never synced" state (no row) and a
force-resync flag. Semantics:
- After an upload: `sync_time = local.updated_time` (the item's own timestamp, not the clock).
- After a download or a conflict resolution: `sync_time = min(remote.updated_time, now)`.
- Upload candidates: no row, or `sync_time < updated_time`, or force.
- Upload conflict test: `remote.updated_time (parsed) > sync_time`.
- Also keep a `deleted_items` list (type, id) for local permanent deletes (section 7) and the delta cursor.

### 4.6 Auto-merge (base content)

When `sync.autoMergeConflicts` is on (`services/conflict/isAutoMergeEnabled.ts`), a note conflict runs a
3-way merge of title and body against the base stored in `sync_items.base_*`. A clean merge saves the result
with `updated_time = max(now, remote+1)` so that it uploads as a normal change. A partial merge reduces both
sides before the conflict copy is made (`handleConflictAction.ts:86-170`). Locked or encrypted notes are never
merged (`:91`). **A minimal client can skip this safely.** It is local-only, and the wire result is either a
normal note update or a normal conflict note. Your conflict copy will just contain more text than Joplin's
would.

### 4.7 End of sync (`:1496-1616`)
Errors are classified, the sync lock is released (no-op), and if outgoing changes remain, another sync is
scheduled.

---

## 5. Resources

- **Remote:** metadata in `<id>.md` (type_ 4) and the blob in `.resource/<id>` with no extension.
- **Upload order:** blob first, then metadata (`Synchronizer.ts:1012` before `1037`; `ItemUploader.ts:66-68`
  says "the blob should be uploaded before the metadata"). The blob is re-uploaded only when there is no
  `sync_items` row, or `sync_time < blob_updated_time`, or `force_sync` is set (`Synchronizer.ts:1005-1013`).
  So a metadata-only change re-uploads only the `.md` file.
- **Encryption** (`models/Resource.ts:249-282`): when E2EE is on and the item may be encrypted
  (`models/utils/itemCanBeEncrypted.ts`: not published, and not in a share without a key), the plaintext file
  is encrypted with FileV1 into the local `.crypted` path and that file is uploaded. The *uploaded metadata*
  carries `encryption_blob_encrypted: 1`, while the local DB keeps 0. Because `encryption_blob_encrypted` is
  not in keepKeys, that flag sits inside the encrypted metadata ciphertext. Without E2EE, the plaintext blob is
  uploaded and the flag is 0.
- **blob_updated_time:** set to `now` when the blob content changes (`Resource.ts:436-460`). A new resource
  without one gets `blob_updated_time = updated_time`, so the value is the same on every client
  (`Resource.ts:689-700`). It is the only thing that turns a resource conflict into a real conflict
  (`Resource.ts:517-530`). **You must preserve it.**
- **Download / fetch flow:** the delta step saves the metadata and sets `resource_local_states.fetch_status=0`
  (`Synchronizer.ts:1353`). `ResourceFetcher` later sets status 1 (started), runs `get('.resource/<id>',
  {target:'file'})` into the local path (`.crypted` name if `encryption_blob_encrypted`), then sets status 2
  (done) or 3 (error) (`services/ResourceFetcher.ts:181-200`; constants at `Resource.ts:64-67`). The download
  mode is a local setting: `always` / `auto` / `manual` (`models/settings/builtInMetadata.ts:498-512`).
  Decryption runs afterwards (`Resource.ts:195-236`).
- **Do not upload a resource whose blob you do not have.** Joplin marks such a resource sync-disabled instead
  (`Synchronizer.ts:955-992`). Only a resource you created or changed locally has a blob you can upload.
- **Size limits:** clients reject downloads of 100 MB or more on mobile only (`Synchronizer.ts:182-185,
  1348-1351`). Uploads of 10 MB or more only log a warning (`:1001-1003`). Dropbox: one `files/upload` call,
  with no upload session (`file-api-driver-dropbox.js:184-208`). **[UNCERTAIN, Dropbox API docs, not this
  source]**: Dropbox caps a single `files/upload` at 150 MB. Joplin turns `payload_too_large` into a
  sync-disabled item.
- **Orphans:** Joplin auto-deletes resources that no note references, after `revisionService.ttlDays`
  (default 90 days) (`services/ResourceService.ts:131-135`). References come from note bodies (`:/<id>`) and,
  for locked notes, from `extracted_resource_ids` (`ResourceService.ts:59, 80-82`).

---

## 6. E2EE in sync

### 6.1 What gets uploaded
`serializeForSync` (`BaseItem.ts:547-605`) behaves as follows:
- If E2EE is off locally, the class cannot be encrypted (MasterKey), or the item may not be encrypted
  (published or in a keyless share): the plaintext serialization is uploaded. If the item is still
  `encryption_applied`, it throws `cannotSyncEncrypted`.
- Otherwise: an item that is already encrypted throws `cannotEncryptEncrypted`. Else the whole plaintext
  serialization is encrypted (with the share key if it is in a share, else the active key), and an item made of
  keepKeys + `encryption_applied: 1` + `encryption_cipher_text` is uploaded.
- E2EE state is the *local* `syncInfoCache.e2ee` (`syncInfoUtils.ts:670-672`).

### 6.2 Master keys and enabling E2EE
- Master keys live **only in info.json** (`masterKeys[]`). `MasterKey.save` writes to the local SyncInfo
  (`models/MasterKey.ts:51-77`). Legacy type-9 `.md` items are only *read* (section 4.3, step 5).
- Enabling E2EE (`services/e2ee/utils.ts:20-39, 93-99`): generate a master key (256 random bytes as hex,
  encrypted with the master password using KeyV1, `EncryptionService.ts:329-348`), add it to `masterKeys`, set
  `e2ee=true` and `activeMasterKeyId`, then `markAllNonEncryptedForSync()`. That sets `force_sync=1` on
  every *existing* `sync_items` row for the decrypted notes, folders, resources, tags, note_tags and revisions
  (`BaseItem.ts:1120-1141`). The next sync uploads the new info.json first, then **re-uploads every item and
  every resource blob**: `force_sync` forces the blob too (`Synchronizer.ts:1011`).
- Another client that receives `e2ee=true` through the merge runs the same `setupAndEnableEncryption`
  locally. That also force-syncs its non-encrypted items (`Synchronizer.ts:673-680`).
- Disabling E2EE: `forceSyncAll()` re-uploads everything as plaintext (`e2ee/utils.ts:41-54`). Other clients
  that still have e2ee on hit `e2eeEnabledStateConflict` (section 2.3).
- After download, an encrypted item is stored as it is (`encryption_applied=1`). A background
  DecryptionWorker decrypts it later **without changing `updated_time`**, so decryption never causes a
  re-upload (`BaseItem.ts:608-632`).

### 6.3 ppk
- **Not needed for E2EE on Dropbox.** The ppk is used to wrap master keys for Joplin Server/Cloud sharing
  (`encryption_method 6` = Custom, `ppk.ts:262-311`). However, **Joplin creates one automatically** on any sync
  where neither side has a ppk and the master password is known (`Synchronizer.ts:385-393, 574`). Expect one
  to show up in info.json.
- Format: `publicKey` is `"rsa-v2;" + <JWK JSON>` for RSA-OAEP-2048/SHA-256 (the default,
  `ppk.ts:29-40, 93-118`; `ppk/webCrypto/WebCryptoRsa.ts:24-56`). Legacy `rsa-v1` has no prefix and is a PKCS#1
  PEM (`ppk/RSA.node.ts`). `rsa-v3` (4096) exists but is not the default. `privateKey.ciphertext` is the
  private key (JWK JSON or PEM) encrypted with **SJCL4** (sjcl JSON: AES-256-CCM, PBKDF2 10000 iterations,
  ts 64) under the master password (`ppk.ts:122-131`, `EncryptionService.ts:510-523`). Note that this is *not*
  the JED/KeyV1 format.
- **Go client:** preserve `ppk` exactly. Do not generate one unless you implement exactly this format. If you
  do generate one, its `updatedTime` will compete in the merge.

### 6.4 Note lock (`is_locked`, JLD01, `noteLockKey`)
- **What it is:** a per-note password lock. When `is_locked=1`, the note **body** is replaced by a ciphertext
  string that starts with `JLD01`. It is the JED01 string format with identifier `JLD`
  (`EncryptionService.ts:23-50, 838-847`). It is encrypted with the **note lock key**, a master-key-style
  entity stored as `info.json.noteLockKey` together with a lineage id `syncMigrationId`
  (`services/noteLock/NoteLockKey.ts:32-60`, `NoteLockService.ts:51-86`). The **title is not encrypted**
  (`NoteLockNote.ts:39-53` touches the body only). `extracted_resource_ids` holds a comma-separated list of the
  resource ids referenced by the plaintext body, so that orphan cleanup still works
  (`NoteLockNote.ts:46-50`, `Note.ts:194-201`). Revisions of locked notes carry `is_locked=1` and ciphertext
  bodies (`RevisionService.ts:84-108`). The schema also has `resources.is_locked` (`database/migrations/50.ts`).
  **[UNCERTAIN]** No code in lib sets `resources.is_locked`. Preserve it anyway.
- With E2EE on, `is_locked` and `extracted_resource_ids` are keepKeys, so they stay visible outside the
  envelope (`BaseItem.ts:593`). The JLD01 body sits *inside* the JED01 envelope, which means double
  encryption.
- The feature is behind `featureFlag.noteLock` locally (`noteLock/isNoteLockEnabled.ts`), but the sync-level
  checks run no matter how the flag is set (`Synchronizer.ts:545, 580-591`).
- **What a client without note lock MUST do:**
  1. Round-trip `is_locked` and `extracted_resource_ids` exactly, and never change them.
  2. Treat any note with `is_locked=1` as **read-only**. Do not edit, merge or re-save its body. Show a
     placeholder. Joplin's own CLI shows "The content of this note is locked" (`NoteLockNote.ts:9-12`).
  3. Do not write a body starting with a valid JLD header into a note with `is_locked=0`, and do not write a
     plaintext body into a note with `is_locked=1`. (Joplin has a fallback: if a plaintext body arrives without
     an `is_locked` field, it encrypts the body when the stored note is locked, `Note.ts:1034-1043`. Do not
     rely on that.)
  4. Never upload an info.json that removes or changes `noteLockKey` / `syncMigrationId`.
  5. If you claim `appMinVersion >= 3.7.0` and still edit locked notes, you break the guarantee that
     `checkIfCanSync` gives (`syncInfoUtils.ts:831-838`).
  6. If you auto-merge, exclude locked notes (as Joplin does, `handleConflictAction.ts:91`).

---

## 7. Deletions

- **Trash (soft delete):** moving to trash sets `deleted_time = now` *and* `updated_time = now` on notes
  (`models/Note.ts:1169-1193`), and `deleted_time` on folders and, recursively, their children
  (`models/Folder.ts:145-191`). This is an ordinary **update**: the item stays on the remote with
  `deleted_time != 0`. `deleted_time` is a keepKey. Trash auto-empty is a local setting (90 days by default,
  `builtInMetadata.ts:2638-2660`), and when it runs it becomes a permanent delete.
- **Permanent delete:** `BaseItem.batchDelete` inserts a `deleted_items (item_type, item_id, deleted_time,
  sync_target)` row **for every known sync target** (`BaseItem.ts:340-383`). The DELETE_REMOTE step removes
  the remote file(s) and then the row (section 4.1). Exceptions: deletes caused by sync use
  `trackDeleted:false`, and conflict notes that are not eligible for sync are skipped (`:345-353, 370`).
  Deleting a folder permanently deletes its notes and sub-folders by default (`deleteChildren:true`,
  `Folder.ts:145-177`). Each of them is tracked.
- **Remote deletes arriving through delta:** deleteLocal without tracking. Folders are deferred, and any notes
  still inside them become `is_conflict=1` (section 4.3, step 8). **If you delete a folder remotely, delete
  (or trash) its notes too.** Otherwise other clients turn those notes into conflicts.
- The rows are removed once processed. The limits for multi-target setups are described in
  `BaseItem.ts:385-393`.

---

## 8. Dropbox driver

Files: `file-api-driver-dropbox.js`, `DropboxApi.js`, `SyncTargetDropbox.ts` (sync target id **7**).

- **Hosts:** `https://api.dropboxapi.com/2/<route>` (JSON) and `https://content.dropboxapi.com/2/<route>`
  for `files/upload` / `files/download` (octet-stream, arguments in the `Dropbox-API-Arg` header)
  (`DropboxApi.js:48-51, 115-122`). Auth header: `Authorization: Bearer <token>` (`:111-113`).
- **Routes used:**
  - `files/get_metadata {path}` → stat. `not_found` → null. `updated_time` = `server_modified` (`driver:28-54`).
  - `files/list_folder {path, include_deleted:true}` / `files/list_folder/continue {cursor}` → delta (`driver:68-98`).
  - `files/list_folder {path}` (+continue until `has_more` is false) → list (`driver:100-120`).
  - `files/download` with `Dropbox-API-Arg: {"path":…}`. POST with an empty body. iOS uses GET plus a random
    `If-None-Match` header (`driver:122-168`). `not_found` → null. `restricted_content` → `rejectedByTarget`.
  - `files/upload` with `{"path", "mode":"overwrite", "mute":true}` (`driver:184-208`).
  - `files/create_folder_v2` (`path/conflict` ignored), `files/delete_v2` (`not_found` ignored)
    (`driver:170-222`).
  - `files/delete_batch` + `files/delete_batch/check` polling every 2 s. Only used by `clearRoot`
    (`driver:232-252`).
- **Path root:** the base dir is `''` (`SyncTargetDropbox.ts` `initFileApi`), so the root is `""` and items are
  `/<id>.md`. That is the root of the app sandbox, `/Apps/Joplin` as seen in the user's Dropbox
  (`readme/apps/sync/dropbox.md`). **[UNCERTAIN, external]**: the app folder name and the Dropbox app type are
  set in Dropbox's developer console, not in the code. The app key/secret in `parameters.ts:35-53` belong to
  Joplin. **For your client:** a Dropbox app you register with "App folder" access gets `/Apps/<your app name>`
  and **cannot see Joplin's data**. To share data with Joplin you need either a "Full Dropbox" app that uses
  root `/Apps/Joplin` (prefix every path), or Joplin's own app key (check its terms first). OAuth in Joplin is
  the plain `response_type=code` flow, exchanged at `https://api.dropboxapi.com/oauth2/token`
  (`DropboxApi.js:44-96`). It has no refresh-token handling, and a 401 clears the token (`:98-104, 183-186`).
  **[UNCERTAIN]** New Dropbox apps get short-lived tokens. Use `token_access_type=offline` and refresh tokens.
- **Delta:** non-recursive `list_folder` on the root with `include_deleted:true`. Entries are turned into
  `{path: md.name, updated_time, isDir, isDeleted (when .tag=='deleted')}` (`driver:44-62`). Because `name` is
  used, entries are bare file names, and nothing under `.resource/` is listed (non-recursive). The context is
  `{cursor}` (`driver:79-83`). `hasMore` comes from `has_more`. An invalid cursor (HTTP 400 or an error
  containing `reset`) is cleared and the listing restarts from scratch (`driver:87-94`). The first sync, or a
  reset, lists everything, including past deletions, which are skipped when there is no local copy.
- **Cursor storage:** the synchronizer returns `{delta: {cursor}}`. Joplin stores it as JSON in setting
  `sync.7.context` after each page and at the end (`Synchronizer.ts:1445-1463`, `registry.ts:188-210`). A
  cancelled run keeps the previous cursor.
- **Retry / rate limits:** `DropboxApi.exec` retries only errors whose `error_summary` contains
  `too_many_write_operations`, up to 3 attempts, sleeping 2 s then 4 s (`DropboxApi.js:197-208`). On top of
  that, `FileApi.tryAndRepeat` retries every call up to 3 more times for Dropbox (`driver:14-16`), sleeping
  4, 7, 10 s, except for 401/403, `rejectedByTarget`, `isReadOnly`, `methodNotSupported` and `failSafe`
  (`file-api.ts:68-114`). **`Retry-After` is not honoured** and `too_many_requests` (429) is not handled
  specially. The error `code` is Dropbox's `error_summary` string, matched by substring (`driver:23-26`,
  `DropboxApi.js:168-180`).
- **Quirks:** `supportsAccurateTimestamp`, `supportsMultiPut`, `supportsMultiDelete` and `supportsLocks` are
  all false (none are set in the driver; `file-api.ts:183-209`), so every delta entry is downloaded and parsed.
  `setTimestamp`, `move` and `format` are not supported. Upload-phase cost per previously synced item:
  `get_metadata` + `download` + `upload`.

---

## 9. Item types

`ModelType` (`BaseModel.ts:12-33`): 1 Note, 2 Folder, 3 Setting, 4 Resource, 5 Tag, 6 NoteTag, 7 Search,
8 Alarm, 9 MasterKey, 10 ItemChange, 11 NoteResource, 12 ResourceLocalState, 13 Revision, 14 Migration,
15 SmartFilter, 16 Command, 17 NoteEmbedding, 18 ConflictNoteState, 19 ChatConversation, 20 ChatMessage.

**Synced types** (`BaseItem.ts:83-91`): 1, 2, 4, 5, 6, 9 (download only), 13. An unknown `type_` on the remote
raises `unknownItemType`, which **aborts Joplin's whole sync** (`BaseItem.ts:200-213`,
`Synchronizer.ts:1520-1522`). Never invent new types.

Serialized fields are all DB columns of the table (`BaseModel.ts:234-245`, `JoplinDatabase.ts:186-197`).
Current columns (`services/database/types.ts` `databaseSchema`):
- notes: altitude, application_data, author, body, conflict_original_id, created_time, deleted_time,
  encryption_applied, encryption_cipher_text, extracted_resource_ids, id, is_conflict, is_locked, is_shared,
  is_todo, latitude, longitude, markup_language, master_key_id, order, parent_id, share_id, source,
  source_application, source_url, title, todo_completed, todo_due, updated_time, user_created_time,
  user_data, user_updated_time
- folders: created_time, deleted_time, encryption_*, icon, id, is_shared, master_key_id, parent_id,
  share_id, title, updated_time, user_created_time, user_data, user_updated_time
- resources: blob_updated_time, created_time, encryption_applied, encryption_blob_encrypted,
  encryption_cipher_text, file_extension, filename, id, is_locked, is_shared, master_key_id, mime,
  ocr_details, ocr_driver_id, ocr_error, ocr_status, ocr_text, share_id, size, title, updated_time,
  user_created_time, user_data, user_updated_time
- tags: created_time, encryption_*, id, is_shared, parent_id, title, updated_time, user_created_time,
  user_data, user_updated_time
- note_tags: created_time, encryption_*, id, is_shared, note_id, tag_id, updated_time, user_created_time,
  user_updated_time
- revisions: body_diff, created_time, encryption_*, id, is_locked, item_id, item_type, item_updated_time,
  metadata_diff, parent_id, title_diff, updated_time

**Passing types through (tags, note_tags, revisions, and anything else you do not model):**
- Receiving is safe if you just ignore them: nothing on the wire needs an acknowledgement. Recommended: store
  them as raw text keyed by id with `type_` and `updated_time`, so that you can show tags later and never
  confuse ids.
- **Never upload, rewrite or delete** types you do not model. In particular, do not "clean up" note_tags whose
  note you deleted. Joplin handles that itself.
- For the types you *do* model (notes, folders, resources): **keep every field you parsed, including ones you
  do not understand**, and write them back unchanged when you edit (`user_data`, `application_data`,
  `share_id`, `master_key_id`, `is_shared`, `icon`, `order`, `markup_language`, `ocr_*`,
  `extracted_resource_ids`, `is_locked`, `deleted_time`, `conflict_original_id`, …). Joplin's own parser
  *drops* unknown fields (`removeUnknownFields`, `BaseItem.ts:668-669`). That is why appMinVersion exists.
- When you edit an item, set `updated_time` (and `user_updated_time`) to now. Never send a value in the future
  (`Synchronizer.ts:852-861`).
- Revisions: other clients create them locally. A client that writes no revisions is compatible.
- Encrypted items you cannot decrypt (for example, a key you lack): store them as they are, never upload them,
  and never treat them as deleted.

---

## 10. Sync version and migrations

- Supported sync version: `syncVersion: 3` (`models/Setting.ts:306`). Migrations: 1, 2, 3
  (`MigrationHandler.ts:21-26`, `migrations/*.ts`).
- `checkCanSync` (`MigrationHandler.ts:70-81`, called from `Synchronizer.ts:563`): if the remote version is
  higher than supported, throw `outdatedClient` ("upgrade your app"). If it is lower, throw
  `outdatedSyncTarget`, and the app schedules an upgrade (`Synchronizer.ts:752-754`; the user-driven flow is
  in `readme/dev/spec/sync_lock.md` "Sync Target Migration"). Version 0 (empty target) is set up automatically
  (section 1).
- **Third-party client:** if `version == 3`, sync. If the remote is empty (no `info.json` and no
  `.sync/version.txt`, *and* you have never synced with this target), you may set it up as in section 1. In
  **every other case, refuse to sync and tell the user to run a current Joplin desktop client.** That covers
  `version > 3`, `version 1/2`, and a missing `info.json` after earlier syncs (failSafe). Do not implement
  migrations.

---

## 11. Minimal compatible client checklist

**MUST**
1. Read `info.json` first. Refuse to sync if `version != 3`, if `appMinVersion` is above what you implement,
   or if `info.json` is missing after you have synced before (failSafe). Re-check after each delta page.
2. Write `info.json` only when you change it (for example when you enable E2EE). Merge with the section 2.3
   rules. Preserve `masterKeys`, `ppk`, `noteLockKey`, `syncMigrationId`, `revisionService*` and unknown keys.
   Never lower `version` or `appMinVersion`. Never set `e2ee` from true to false without the user's explicit
   choice.
3. Use the item's own `updated_time` (parsed from the `.md` body) for every decision. Ignore Dropbox
   `server_modified` except for its role in the delta.
4. Before overwriting `<id>.md` for an item you synced before: download it, and if
   `remote.updated_time > sync_time`, handle a conflict (remote wins, and keep the local copy as a new note
   with `is_conflict=1` and `conflict_original_id`). Never blindly overwrite.
5. After an upload, store `sync_time = item.updated_time`. After a download, store
   `sync_time = min(remote.updated_time, now)`.
6. Upload a resource blob before its `.md`. Keep `blob_updated_time` and set it when you change the blob. With
   E2EE on, upload the blob FileV1-encrypted and set `encryption_blob_encrypted: 1` inside the encrypted
   metadata.
7. With E2EE on, upload every item encrypted (except those marked `is_shared`, or in keyless shares). Encrypt
   with the active master key. After enabling E2EE, force-upload everything again, including blobs.
8. Keep every field of notes, folders and resources as it came in. Preserve `is_locked`, `extracted_resource_ids`
   and the JLD01 bodies, and treat locked notes as read-only.
9. When you permanently delete a folder, also delete or trash its notes and sub-folders. Prefer the trash
   (`deleted_time`) over permanent deletion.
10. Ignore every remote path that is not `<32 chars>.md` at the root. Skip malformed items (id mismatch, a bad
    id format, `file_extension` containing `/`, `\` or `..`) instead of aborting.
11. Persist the Dropbox cursor only after a page has been fully applied. Restart from scratch when the cursor
    is invalid.

**MUST NOT**
1. Upload items you could not decrypt, or items whose `encryption_applied=1`.
2. Upload or rewrite master keys as `.md` items (type 9). Create new item types. Rewrite tags, note_tags or
   revisions that you only pass through.
3. Delete remote files you did not create through a tracked local permanent delete, especially `locks/`,
   `temp/`, `.sync/`, `.resource/<id>` of live resources, or unknown files.
4. Write lock files, or depend on locks for safety.
5. Edit `is_locked` notes, unlock them, or change `noteLockKey`.
6. Send `updated_time` values in the future, or reuse ids (ids are random 32-char lowercase hex uuids).
7. Treat a missing or empty listing as "everything deleted". Apply a wipe-out failsafe the way Joplin does
   (90%, `file-api.ts:642-649`).
8. Upload a resource `.md` whose blob you do not have locally (other clients would download a dangling
   reference, and Joplin would itself mark it sync-disabled).
