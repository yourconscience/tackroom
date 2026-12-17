-- Window half: a palette command and a key bind that open the tackroom block,
-- or focus the one already open in this window.

local KIND = "tackroom-crons.tackroom"
-- The block's old id, which opens the same panel on its Crons tab.
local OLD_KIND = "tackroom-crons.crons"

local function open_tackroom(cx)
	for _, pane in ipairs(cx.session:panes()) do
		if pane.kind == KIND or pane.kind == OLD_KIND then
			cx.layout:focus(pane.pane)
			return
		end
	end
	if cx:new_block(KIND, nil, "beside") == nil then
		cx:toast("error", "tackroom is not loaded on this host", "Install the plugin where your panes run.")
	end
end

tern.command({
	id = "open",
	title = "Open tackroom",
	icon = "clock",
	run = open_tackroom,
})

tern.bind("ctrl+alt+c", "plugin.tackroom-crons.open")
