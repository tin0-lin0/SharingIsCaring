// Rebuild the Windows multi-resolution icon from the editable browser mark.
// Run from the project directory after installing @resvg/resvg-js in .local.
const fs = require("node:fs");
const { Resvg } = require("../.local/node_modules/@resvg/resvg-js");
const source = fs.readFileSync("web/icon.svg");
const sizes = [16,20,24,32,40,48,64,96,128,256];
const directory = Buffer.alloc(6 + 16 * sizes.length);
directory.writeUInt16LE(1,2);
directory.writeUInt16LE(sizes.length,4);
let offset = directory.length;
const images = sizes.map((size,i) => {
  const png = new Resvg(source,{fitTo:{mode:"width",value:size}}).render().asPng();
  const pos = 6 + i*16;
  directory[pos] = directory[pos+1] = size % 256;
  directory.writeUInt16LE(1,pos+4);
  directory.writeUInt16LE(32,pos+6);
  directory.writeUInt32LE(png.length,pos+8);
  directory.writeUInt32LE(offset,pos+12);
  offset += png.length;
  return png;
});
fs.writeFileSync("app.ico",Buffer.concat([directory,...images]));
