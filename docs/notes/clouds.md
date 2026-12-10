# Volumetric clouds

A layer of cloud in `render.Post`'s sky: `Atmosphere.Clouds`
(`render/clouds.go`), with the cloud itself in the shared WGSL library
(`render/wgsl/cloud.go`) so a second renderer can march the same volume.
This note is what it is, what was measured and what is left; update it in
the commit that changes a row.

## What it is

- **The model** is the one Schneider described for Horizon Zero Dawn: a
  weather map says where clouds stand and of what kind, a low-frequency
  noise volume (Perlin-Worley, 128³) gives them their shape, a
  high-frequency one (Worley, 64³) erodes their edges into wisps below and
  billows above. The cover cuts the shape noise, so a scattered sky is
  separate clouds and an overcast one a deck.
- **A cumulus is a heap, not a slab** (2026-12-09, after the first look
  in Harbor read as boxes with flat bottoms): each cloud reaches its
  height only in its middle and is low at its rim, the height differs
  from cloud to cloud and carries towers about as wide as they are tall,
  each cloud's base stands at its own level (up to a tenth of the layer
  apart), the cloud thickens gradually above the base, and the detail
  eats deepest there.
- **The light**: the optical depth toward the sun from a short march
  (six steps, each 1.7 times the last, about 1.3 km), a sum of five
  octaves for the light scattered more than once (each flatter, deeper
  reaching, keeping 0.6 of the energy), a two-lobe Henyey-Greenstein
  phase, the sky's light from above and the sunlit ground's from below,
  and Hillaire's energy-conserving step. The sun and the sky's colours
  are the `Atmosphere`'s own, so a look's clouds follow its light.
- **The layer** is a shell between two altitudes round a planet, so
  clouds sink toward the horizon. Altitudes are worked out from
  differences, never from the radius, so 32-bit floats hold them.
- **The cost** is kept down as Nubis does it: the cloud target is half
  the picture's size (or full, `Clouds.Resolution` 1), and one texel of
  each 2×2 block is marched a frame, a sixteenth of the picture's pixels
  at half size. The rest come from the frames before, carried to where
  the camera's move puts them and held to the range of this frame's
  texels.
- **Against the scene**: a pixel whose surface is nearer than the layer's
  near edge shows no cloud, decided pixel by pixel at full resolution (so
  sky seen through a crane's lattice keeps its cloud); scenery standing
  in the layer ends the march, and the combine weights the four cloud
  texels round a pixel by depth.
- **Shadows on the ground**: a 512² map of a 16 km square round the eye,
  each texel what is left of the sunlight at that place (sixteen samples
  of the broad shape toward the sun), redrawn every fourth frame. It
  stays put until the eye is 4 km from its middle, then moves to a second
  texture, so a renderer never reads a map with another's place.
  `Post.CloudShadow` hands it out, `Renderer3D.SetCloudShadow` takes it
  (View3D connects them) and the material shader dims its sunlight by
  it, moving a point's place in the map toward the sun by its height.
  `Clouds.Shadow` sets how dark (0.85 unless set; negative for none).
  The light shafts read the same map at every step of their march (both
  the shadow-map and the traced variants), so a cloud overhead cuts a
  shaft as a wall does; the sea takes it in its glint, as any material,
  and in the light that comes through its crests. Particles (smoke)
  and the plain pipeline (`Draw`, `DrawPBR`, `DrawLambert`, lines, the
  skinned legacy path) read it too, through `wgsl.CloudShadow`, which
  reads the texels itself and so needs no sampler.
- **The noise** is built on the GPU on first use, once per device (a
  compute shader writes the volumes a slab at a time). A `Post` with no
  clouds pays for one uniform buffer.

Every loop in the shaders has a fixed bound (the rule in
`raytracing.md`).

## Status

| ✓ | step | verify |
| --- | --- | --- |
| [x] | 3D textures in `gpu` (`CreateTexture3D`, `CreateView3D`, `WriteTexture3D`, `TextureStorageBinding`), native and web | the cloud tests read them |
| [x] | The volume, its light and the march (`wgsl.CloudGeom`, `CloudVolume`, `CloudNoise`) | `TestPostClouds`, `TestPostCloudsOvercast`, `TestCloudSegment`; `CLOUD_DUMP=dir go test ./render -run TestPostCloudsDump` writes five skies at 1280×720 to look at |
| [x] | The pass in `Post`: quarter-rate march, history, depth-aware combine | `TestPostClouds` (the slab in front is untouched; a still camera's picture settles) |
| [x] | Cost by quality tier (`QualityBudget.CloudSteps`, `CloudLight`, `CloudFull`: 64/4, 96/6, 128/6, and 160/8 at full resolution for ultra) | `TestQualityBudgetApply` |
| [x] | Harbor's four looks carry a layer (`-skip clouds` leaves it out) | `harbor -look golden -cam "0,1.7,0,1.2,0.45" -screenshot out.png` |
| [x] | Cumulus as heaps: domed, of differing heights, towers, bases at differing levels and ragged | the dumps; `harbor -look golden -cam "0,60,0,1.2,-0.25"` |
| [x] | Cloud shadows on the ground, in `Renderer3D`'s material sunlight | `TestPostCloudShadow` (a floor from 1400 m: part in shadow, part in the sun; even with `Shadow` −1) |
| [x] | Cloud shadows in the light shafts and on the sea | `TestPostCloudShadowShafts` (lit air over a black floor is dimmer), `TestPostCloudShadowSea` |
| [x] | Cloud shadows on particles and in the plain pipeline | `TestPostCloudShadowParticles` (white puffs over a black floor: 3% dimmer overall, those under cloud visibly so in the dump), `TestPostCloudShadowPlain` (4%: that pipeline tone-maps and adds ambient itself) |
| [ ] | Cloud shadows in the rest: a canopy's transmitted light, `GlowSky`, the path tracer | a crown under a cloud does not glow |
| [ ] | Measure on the target (an RTX 3050 laptop at 1920×1080): the pass alone, each tier | `harbor -bench` with and without `-skip clouds` |
| [ ] | In motion: the history under a turning and a travelling camera, and wind, looked at in a window (only a still camera is tested) | by eye; then a test that moves the camera |
| [ ] | Flying through the layer: the march's first step and the history's distance are set for clouds seen from outside | Drone Pilot or PTG inside a cloud |
| [ ] | PTG's renderer (`games/ptg/draw`) marching `wgsl.CloudVolume` in place of its own cumulus, on its round planet (the library takes the eye's altitude and a level frame; PTG's up is not y) | PTG, Drone Swarm and Drone Defend screenshots |
| [ ] | Mips for the noise volumes, so far cloud is filtered, not only faded | no shimmer at the horizon under a moving camera |
| [ ] | The clouds in the sky's reflection and its ambient light (puddles and the sea mirror the analytic sky) | a puddle shows a cloud |

## Measured (2026-12-09)

Intel integrated graphics, Harbor golden at 1600×900, medium tier (96 view
steps, 6 light steps, half-resolution target): about 3 ms a frame for the
clouds, from the two cleanest pairs of runs with and without them (27.8
against 24.2 ms, 24.3 against 21.3; with the ground shadow added, 26.7
against 23.6 and 25.8 against 23.8). The machine's frame time drifted by
more than that between other runs, so this is rough. The first run of a
new build spent about 8 s before its first cloud frame (the driver
compiling the shaders, and the noise); later runs under 2 s. Nothing is measured on a discrete GPU yet: the 60 frames a
second on an RTX 3050 laptop that the tiers are set for is an estimate.

## Sources

Schneider, "The Real-time Volumetric Cloudscapes of Horizon Zero Dawn"
(SIGGRAPH 2015) and "Nubis" (2017); Hillaire, "Physically Based Sky,
Atmosphere and Cloud Rendering in Frostbite" (SIGGRAPH 2016); Wrenninge,
"Oz: The Great and Volumetric" (2013), for the octaves. SmartCore's
SmartClouds (github.com/SamG-Coder/SmartCore, MIT) was read beside PTG's
own cumulus on the day; nothing was copied from it.
