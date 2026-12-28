import urllib.request,json
s=json.load(urllib.request.urlopen('http://127.0.0.1/stats'));r=s['rx']
print('Modi',[m for _,m in s['modes']],'Pakete',s['packets']);print(json.dumps({**s['posts'][0],'um':'…'}))
if r:
    g=sorted(b[0]-a[0] for a,b in zip(r,r[1:]));print('Paketabstand median/p95 ms',round(g[len(g)//2]*1e3,1),round(g[int(len(g)*.95)]*1e3,1));print('letzte Pegel',[round(x[2]) for x in r[-6:]],'Beats',sum(x[1] for x in r))
