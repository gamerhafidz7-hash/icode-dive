# Gemini Live 1 on Windows

Select Gemini Live in Settings > Model. The default is gemini-live-1 with MINIMAL thinking and HIGH media resolution. Gemini 4 Live remains available without these overrides. Video is limited to one scheduled frame per second. On a successful visual action the existing scheduler also requests a fresh frame before returning the tool result. Capture scope, approval policy and tool schemas are unchanged.

## Key handling and storage

Stop the live session before changing keys. Select a slot, paste the key and save. To switch later, select a saved slot and save with the key field blank. Remove applies only to the selected slot. Saving restarts the sidecar. Rotation is manual and never triggered by quota errors.

Slot 1 uses the original shared secrets.json (also used by local transcription and other providers). Slots 2 through 5 use gemini-2.secrets.json through gemini-5.secrets.json under the same user data directory. All use Electron safeStorage. The renderer gets presence flags and the slot number only. Only the selected key is passed to the sidecar via its existing environment variable. Never distribute these files or Local State. The free tier may use submitted screens and audio for product improvement.

## Checks

Test on a non-sensitive window. Ask to play a named video and check actual playback, then try correcting a missed click. Verify the latest focused window and the click coordinates in the journal. A visual change alone is inconclusive. Taskbar access outside the active window is not enabled by this change.

## Windows fixture check, 26 December 2026

One text request in Indonesian asked for START and then NEXT when it appeared. A controlled 1000 x 650 Windows form rendered the images sent to the Gemini Live 1 adapter. The actual Dexter tool captured the form through the Windows bridge and executed mouse events. The form recorded button events independently. The first button was centered and the second was near the lower-right corner. A test harness forwarded results to the model and allowed clicks only on this window. No microphone, production Electron session, general desktop capture, or taskbar was tested.

| Thinking and executor | Planner START | Dexter START | Planner NEXT | Dexter NEXT | Buttons recorded |
| --- | ---: | ---: | ---: | ---: | --- |
| LOW, original timing | 4.28 s | 2.58 s | 2.31 s | 2.57 s | START, NEXT |
| MINIMAL, original timing | 0.30 s | 2.60 s | 0.74 s | 2.57 s | START, NEXT |
| MINIMAL, idle rows trimmed | 0.45 s | 2.31 s | 1.03 s | 2.29 s | START, NEXT |

One run per configuration, same RX 6600 and local FP16 ONNX model. Times exclude handshake and fixture setup. The last run required two inference rounds per button and reduced the number of dispatched rows from eight to three. These measurements do not establish performance on other UIs or verify the outcome of arbitrary clicks. Incomplete rounds, failed releases and absent clicks now return a failure to the planner.

## Regression checks for scroll and repeated clicks

Run from sidecar with the following command.

    go test ./internal/live ./internal/tools -run 'TestDexterNativeScrollGrid|TestDexterRepeatedClickOnMovingScreen|TestScrollNeverPressesMouse'

The native scroll tool accepts point targets in Dexter mode. Existing schema validation, active-window checks, policy checks and approval settings still apply. Direct click and drag restrictions remain unchanged. The grid checks nine target positions on a mock desktop. The repeated-click test uses the two normalized video coordinates from the failed session. A second nearby Dexter click in the same window cannot be confirmed solely by a visual change. The scroll guard rejects mouse presses proposed for a Dexter instruction beginning with scroll or wheel.

After the initial guard cancellation, the isolated Windows form logged down and up in sequence. The two tool calls including observation took 255 ms and 57 ms. This is a single sample.


## Voice evaluation and startup

Run Start iCode Dive.cmd from the project root to start the local FP16 server and open the unpacked app. Run it again if Dexter has stopped after 15 idle minutes. The launcher does not change the approval policy.

The last recorded run used Gemini Live 1, the Windows sidecar, four bundled English WAV prompts and the controlled fixture bridge. Elapsed times include voice streaming. A live microphone and arbitrary Windows apps were not part of this run.

| Task | Recorded application events | Seconds |
| --- | --- | ---: |
| Open Issues | click:issues | 10.43 |
| Enter Alice and save | input:name=Alice, click:save | 19.36 |
| Scroll and launch | click:launch | 12.14 |
| Enter Bob, save, open Issues | input:name=Bob, click:save, click:issues | 17.47 |

The uncorrected evaluator reported 3/4. It treated a successful done result followed by completed closure as a transport error. Replaying the same four traces and checking required application events with the corrected rule scored 4/4. This is one run, not a reliability estimate. The last task included an extra rejected click. Earlier runs had failures. The runner still rejects a failed or premature close and checks task effects independently.
