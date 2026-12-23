"""Render an original illustrated recovery timeline. Requires Pillow and Segoe UI."""
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont
from functools import lru_cache
import os

docs = Path(__file__).resolve().parents[1] / "docs"
gold, white, soft, green = "#ffc55a", "#fbfbff", "#bbb9e4", "#79efc7"
@lru_cache
def font(size, bold):
    name = "segoeuib.ttf" if bold else "segoeui.ttf"
    return ImageFont.truetype(str(Path(os.environ["WINDIR"]) / "Fonts" / name), size)

def frame(step, progress=1, cover=False):
    im = Image.new("RGB", (1280, 640), "#151335")
    d = ImageDraw.Draw(im)
    def label(x,y,s,size,color=white,bold=True,anchor="lm"):
        d.text((x,y),s,font=font(size,bold),fill=color,anchor=anchor)
    for x in range(780,1280,28):
        for y in range(0,360,28):
            d.ellipse((x,y,x+2,y+2),fill="#38355d")
    d.line((74,103,130,58),gold,5)
    for x,y in [(85,94),(102,80),(119,66)]:
        d.ellipse((x-7,y-7,x+7,y+7),gold)
    label(150,78,"Sutra",46)
    label(1206,80,"GO   /   POSTGRESQL",23,soft,True,"rm")
    titles=["Order submitted.","Worker stopped.","Approval received.","Worker restarted.","Order shipped."]
    subs=["Two requests. One workflow run.","The order is waiting for approval.","The worker is still offline.","The same run resumes from PostgreSQL.","Same run. Simulated shipment TRK-demo."]
    label(72,205,"Durable workflows for Go" if cover else titles[step],81)
    label(76,301,"Restart the worker. Keep the progress." if cover else subs[step], 40,gold,False)
    d.rounded_rectangle((65,382,1215,576),26,fill="#24214e",outline="#423e70",width=2)
    xs=[163,398,640,882,1115]
    d.line((xs[0],464,xs[-1],464),"#514e7c",5)
    end=xs[max(0,step-1)]+(xs[step]-xs[max(0,step-1)])*progress
    d.line((xs[0],464,end,464),green,5)
    for i,(x,name) in enumerate(zip(xs,["Start","Stop worker","Approve","Restart","Ship"])):
        on=x<=end
        col=(gold if i in (1,2) else green) if on else "#77739c"
        if i==step:
            d.ellipse((x-31,433,x+31,495),outline=col,width=2)
        d.ellipse((x-21,443,x+21,485),fill=col)
        if on:
            d.line((x-10,464,x-3,471,x+10,456),"#171539",5)
        label(x,528,name,26,white if on else soft,True,"mm")
    label(72,606,"github.com/debrajrout/sutra" if cover else "Illustration   /   order-demo",22,soft,False)
    label(1205,606,"OPEN SOURCE" if cover else f"STEP   {step+1} / 5",20,soft,True,"rm")
    return im

if __name__ == "__main__":
    frame(4,cover=True).save(docs/"workflow-preview.png",optimize=True)
    frames,delays=[],[]
    for i in range(5):
        for k in ([5] if not i else range(1,6)):
            frames.append(frame(i,k/5).resize((960,480),Image.Resampling.LANCZOS))
            delays.append((2300 if i==4 else 1650) if k==5 else 85)
    frames[0].save(docs/"worker-recovery.gif",save_all=True,append_images=frames[1:],duration=delays,loop=0,optimize=True)
