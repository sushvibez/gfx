package render

import (
	"sync"
	"sync/atomic"

	"github.com/sushvibez/gfx/gpu"
)

// postPipes shares Post's pipelines between the Posts of one device: they
// are the same for every Post of a display format, and building them is
// most of what a Post costs (seconds with a slow shader compiler), so a
// second camera view — a preview beside the game's, a thumbnail, the next
// mission — gets them at once.
//
// The cache keeps one reference to each pipeline and hands every Post its
// own (RenderPipeline.Share), which that Post releases as before; the
// cache's references go when the device is released (Device.OnRelease).
var postPipes struct {
	sync.Mutex
	m       map[postPipeKey]*gpu.RenderPipeline
	mods    map[shaderModKey]*gpu.ShaderModule
	devices map[*gpu.Device]bool // devices with a release hook
}

type postPipeKey struct {
	dev    *gpu.Device
	src    string // the whole WGSL source (label alone could hide a variant)
	entry  string
	format gpu.TextureFormat
}

type shaderModKey struct {
	dev *gpu.Device
	src string
}

// pipeBuilds counts what this package's caches and lazy builders compiled:
// shader modules (shaderModule) and render pipelines (postPipeline, the
// skinned material pipelines). A test that warms and then draws holds it
// flat; nothing else reads it.
var pipeBuilds struct{ modules, pipelines atomic.Int64 }

// shaderModule is device's module for a WGSL source, compiled once however
// many pipelines are made from it (each entry point of a pass, each
// variant of the material shader). The cache owns it: the caller does not
// release it, and it lives until the device is released (a module is
// needed again whenever another pipeline of its source is first used, and
// that cannot be known to be over).
func shaderModule(device *gpu.Device, label, src string) (*gpu.ShaderModule, error) {
	postPipes.Lock()
	defer postPipes.Unlock()
	return shaderModuleLocked(device, label, src)
}

func shaderModuleLocked(device *gpu.Device, label, src string) (*gpu.ShaderModule, error) {
	k := shaderModKey{device, src}
	if m, ok := postPipes.mods[k]; ok {
		return m, nil
	}
	m, err := device.CreateShaderModuleWGSL(label, src)
	if err != nil {
		return nil, err
	}
	pipeBuilds.modules.Add(1)
	postPipesHook(device)
	postPipes.mods[k] = m
	return m, nil
}

// postPipesHook makes the maps and has device's entries released with it.
// The lock is held.
func postPipesHook(device *gpu.Device) {
	if postPipes.m == nil {
		postPipes.m = map[postPipeKey]*gpu.RenderPipeline{}
		postPipes.mods = map[shaderModKey]*gpu.ShaderModule{}
		postPipes.devices = map[*gpu.Device]bool{}
	}
	if !postPipes.devices[device] {
		postPipes.devices[device] = true
		device.OnRelease(func() { releasePostPipes(device) })
	}
}

// postPipeline is device's pipeline for (src, entry, format) — built once
// per device and shared; the caller owns (and releases) what it gets.
//
// It blocks while the driver compiles (tens of milliseconds a pass on a
// warm driver cache, seconds on a cold one), so Post asks for a pass's
// pipeline when the pass is first used, and Post.Warm asks before play.
// On the web this is where createRenderPipelineAsync would go: Warm would
// start every build and wait for them together, and a pass whose pipeline
// is still compiling would be left out of the frame (as a failed one is).
func postPipeline(device *gpu.Device, label, src, entry string, format gpu.TextureFormat) (*gpu.RenderPipeline, error) {
	k := postPipeKey{device, src, entry, format}
	postPipes.Lock()
	defer postPipes.Unlock()
	if pl, ok := postPipes.m[k]; ok {
		return pl.Share(), nil
	}
	m, err := shaderModuleLocked(device, label, src)
	if err != nil {
		return nil, err
	}
	pl, err := device.CreateRenderPipeline(&gpu.RenderPipelineDesc{
		Shader: m, VertexEntry: "vs", FragmentEntry: entry, Format: format,
	})
	if err != nil {
		return nil, err
	}
	pipeBuilds.pipelines.Add(1)
	postPipes.m[k] = pl
	return pl.Share(), nil
}

// basePipeline is device's pipeline that every Renderer3D of a target format
// starts with, built once and shared as postPipeline's are: a second
// renderer on the device (another view, a view cube) does not compile them
// again. name tells apart those of one source, and with src and format it
// decides all of desc, whose Shader is filled in here.
func basePipeline(device *gpu.Device, label, src, name string, format gpu.TextureFormat, desc gpu.RenderPipelineDesc) (*gpu.RenderPipeline, error) {
	k := postPipeKey{device, src, "base " + name, format}
	postPipes.Lock()
	defer postPipes.Unlock()
	if pl, ok := postPipes.m[k]; ok {
		return pl.Share(), nil
	}
	m, err := shaderModuleLocked(device, label, src)
	if err != nil {
		return nil, err
	}
	desc.Shader = m
	pl, err := device.CreateRenderPipeline(&desc)
	if err != nil {
		return nil, err
	}
	pipeBuilds.pipelines.Add(1)
	postPipes.m[k] = pl
	return pl.Share(), nil
}

// releasePostPipes drops the cache's references to device's pipelines and
// its modules.
func releasePostPipes(device *gpu.Device) {
	postPipes.Lock()
	defer postPipes.Unlock()
	for k, pl := range postPipes.m {
		if k.dev == device {
			pl.Release()
			delete(postPipes.m, k)
		}
	}
	for k, m := range postPipes.mods {
		if k.dev == device {
			m.Release()
			delete(postPipes.mods, k)
		}
	}
	delete(postPipes.devices, device)
}
