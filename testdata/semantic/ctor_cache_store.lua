local function f()
    local box={}
    local sum=0
    for i=1,3 do
        local rec={x=i,y=10}
        box[i]=rec
        sum=sum+rec.x+rec.y
        sum=sum+rec.x+rec.y
    end
    return sum,box[1]~=box[2]
end
return f()
